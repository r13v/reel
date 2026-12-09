package ff

import (
	"fmt"
	"time"

	"github.com/Eyevinn/mp4ff/mp4"
)

// ProbeInfo summarizes container, video, audio, and chapter metadata read via mp4ff.
type ProbeInfo struct {
	Duration time.Duration
	Video    *VideoTrack
	Audio    *AudioTrack
	Chapters []Chapter
}

// VideoTrack describes the primary video stream.
type VideoTrack struct {
	Codec                   string
	Width                   uint16
	Height                  uint16
	SARNum                  uint32
	SARDen                  uint32
	ColorType               string
	ColorPrimaries          uint16
	TransferCharacteristics uint16
	MatrixCoefficients      uint16
	FullRange               bool
	Duration                time.Duration
	Frames                  uint32
	FPS                     float64
}

// IsBT709 reports whether the video colr box declares BT.709 primaries, transfer, and matrix.
func (v *VideoTrack) IsBT709() bool {
	return v.ColorPrimaries == 1 && v.TransferCharacteristics == 1 && v.MatrixCoefficients == 1
}

// IsSquarePixels reports whether SAR is 1:1.
func (v *VideoTrack) IsSquarePixels() bool {
	return v.SARNum == v.SARDen && v.SARNum > 0
}

// AudioTrack describes the primary audio stream.
type AudioTrack struct {
	Codec      string
	SampleRate uint32
	Channels   uint16
	Duration   time.Duration
	Samples    uint32
}

// Chapter represents an MP4 chapter entry.
type Chapter struct {
	Start time.Duration
	Title string
}

// Probe reads MP4 metadata directly using mp4ff without ffprobe.
func Probe(path string) (*ProbeInfo, error) {
	f, err := mp4.ReadMP4File(path)
	if err != nil {
		return nil, fmt.Errorf("probe %s: %w", path, err)
	}
	if f.Moov == nil {
		return nil, fmt.Errorf("probe %s: missing moov box", path)
	}

	info := &ProbeInfo{}
	if f.Moov.Mvhd != nil && f.Moov.Mvhd.Timescale > 0 {
		info.Duration = time.Duration(float64(f.Moov.Mvhd.Duration) / float64(f.Moov.Mvhd.Timescale) * float64(time.Second))
	}

	for _, track := range f.Moov.Traks {
		probeTrack(track, info)
	}
	info.Chapters = probeChapters(f.Moov)
	return info, nil
}

func probeTrack(track *mp4.TrakBox, info *ProbeInfo) {
	if track.Mdia == nil || track.Mdia.Hdlr == nil || track.Mdia.Mdhd == nil || track.Mdia.Minf == nil || track.Mdia.Minf.Stbl == nil {
		return
	}
	stbl := track.Mdia.Minf.Stbl
	if stbl.Stsd == nil || len(stbl.Stsd.Children) == 0 || stbl.Stsz == nil {
		return
	}

	mdhd := track.Mdia.Mdhd
	var dur time.Duration
	var durSec float64
	if mdhd.Timescale > 0 {
		durSec = float64(mdhd.Duration) / float64(mdhd.Timescale)
		dur = time.Duration(durSec * float64(time.Second))
	}
	samples := stbl.Stsz.SampleNumber
	entry := stbl.Stsd.Children[0]

	switch track.Mdia.Hdlr.HandlerType {
	case "vide":
		if info.Video != nil {
			return
		}
		info.Video = probeVideoEntry(entry, dur, durSec, samples)
		if info.Duration == 0 {
			info.Duration = dur
		}
	case "soun":
		if info.Audio != nil {
			return
		}
		info.Audio = probeAudioEntry(entry, dur, samples)
	}
}

func probeVideoEntry(entry mp4.Box, dur time.Duration, durSec float64, samples uint32) *VideoTrack {
	vt := &VideoTrack{
		Codec:    entry.Type(),
		SARNum:   1,
		SARDen:   1,
		Duration: dur,
		Frames:   samples,
	}
	if durSec > 0 {
		vt.FPS = float64(samples) / durSec
	}
	// Always take coded dimensions from VisualSampleEntryBox, never tkhd.
	v, ok := entry.(*mp4.VisualSampleEntryBox)
	if !ok {
		return vt
	}
	vt.Width = v.Width
	vt.Height = v.Height
	if v.Pasp != nil && v.Pasp.HSpacing > 0 && v.Pasp.VSpacing > 0 {
		vt.SARNum = v.Pasp.HSpacing
		vt.SARDen = v.Pasp.VSpacing
	}
	for _, ch := range v.Children {
		if colr, ok := ch.(*mp4.ColrBox); ok {
			vt.ColorType = colr.ColorType
			vt.ColorPrimaries = colr.ColorPrimaries
			vt.TransferCharacteristics = colr.TransferCharacteristics
			vt.MatrixCoefficients = colr.MatrixCoefficients
			vt.FullRange = colr.FullRangeFlag
		}
	}
	return vt
}

func probeAudioEntry(entry mp4.Box, dur time.Duration, samples uint32) *AudioTrack {
	at := &AudioTrack{
		Codec:    entry.Type(),
		Duration: dur,
		Samples:  samples,
	}
	if a, ok := entry.(*mp4.AudioSampleEntryBox); ok {
		at.SampleRate = uint32(a.SampleRate)
		at.Channels = a.ChannelCount
	}
	return at
}

func probeChapters(moov *mp4.MoovBox) []Chapter {
	// Read chapters from moov/udta/chpl (written by ffmpeg ffmetadata).
	var chapters []Chapter
	for _, ch := range moov.Children {
		udta, ok := ch.(*mp4.UdtaBox)
		if !ok {
			continue
		}
		for _, uch := range udta.Children {
			chpl, ok := uch.(*mp4.ChplBox)
			if !ok {
				continue
			}
			for _, c := range chpl.Chapters {
				chapters = append(chapters, Chapter{
					Start: c.StartTime(),
					Title: c.Title,
				})
			}
		}
	}
	return chapters
}
