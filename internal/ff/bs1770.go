package ff

import (
	"encoding/binary"
	"fmt"
	"math"
	"slices"
)

type LoudnessMetrics struct {
	Finite         bool
	IntegratedLUFS float64
	TruePeakDBTP   float64
	LRA            float64
}

func (m LoudnessMetrics) FormatStats() LoudnormStats {
	if !m.Finite {
		return LoudnormStats{
			InputI:   "-inf",
			InputTP:  "-inf",
			InputLRA: "0.00",
		}
	}
	return LoudnormStats{
		InputI:   fmt.Sprintf("%.2f", m.IntegratedLUFS),
		InputTP:  fmt.Sprintf("%.2f", m.TruePeakDBTP),
		InputLRA: fmt.Sprintf("%.2f", m.LRA),
	}
}

type biquad struct {
	b0, b1, b2, a1, a2 float64
	z1, z2             float64
}

func (f *biquad) step(x float64) float64 {
	y := f.b0*x + f.z1
	f.z1 = f.b1*x - f.a1*y + f.z2
	f.z2 = f.b2*x - f.a2*y
	return y
}

func newKWeightStages() (biquad, biquad) {
	shelf := biquad{
		b0: 1.53512485958697,
		b1: -2.69169618940638,
		b2: 1.19839281085285,
		a1: -1.69065929318241,
		a2: 0.73248077421585,
	}
	highpass := biquad{
		b0: 1.0,
		b1: -2.0,
		b2: 1.0,
		a1: -1.99004745483398,
		a2: 0.99007225036621,
	}
	return shelf, highpass
}

func catmullRomMaxAbs(p0, p1, p2, p3 float64) float64 {
	m := math.Abs(p1)
	if a := math.Abs(p2); a > m {
		m = a
	}
	a0 := -0.5*p0 + 1.5*p1 - 1.5*p2 + 0.5*p3
	a1 := p0 - 2.5*p1 + 2.0*p2 - 0.5*p3
	a2 := -0.5*p0 + 0.5*p2
	a3 := p1
	for _, t := range [3]float64{0.25, 0.5, 0.75} {
		v := math.Abs(((a0*t+a1)*t+a2)*t + a3)
		if v > m {
			m = v
		}
	}
	return m
}

func MeasureLoudnessPCM48kStereo(pcm []byte) LoudnessMetrics {
	totalFrames := len(pcm) / 4
	if totalFrames == 0 {
		return LoudnessMetrics{}
	}

	const hopFrames = 4800
	shL, hpL := newKWeightStages()
	shR, hpR := newKWeightStages()

	numHops := totalFrames / hopFrames
	subEnergies := make([]float64, 0, numHops+1)

	var (
		hopSum   float64
		hopCount int
		totalSum float64
		peak     float64
		l0, l1   float64
		l2       float64
		r0, r1   float64
		r2       float64
	)

	const invScale = 1.0 / 32768.0
	for i := range totalFrames {
		off := i * 4
		sl := float64(int16(binary.LittleEndian.Uint16(pcm[off:off+2]))) * invScale   //nolint:gosec // G115: PCM s16le bit reinterpretation
		sr := float64(int16(binary.LittleEndian.Uint16(pcm[off+2:off+4]))) * invScale //nolint:gosec // G115: PCM s16le bit reinterpretation

		if i >= 3 {
			if p := catmullRomMaxAbs(l0, l1, l2, sl); p > peak {
				peak = p
			}
			if p := catmullRomMaxAbs(r0, r1, r2, sr); p > peak {
				peak = p
			}
		} else {
			if a := math.Abs(sl); a > peak {
				peak = a
			}
			if a := math.Abs(sr); a > peak {
				peak = a
			}
		}
		l0, l1, l2 = l1, l2, sl
		r0, r1, r2 = r1, r2, sr

		kl := hpL.step(shL.step(sl))
		kr := hpR.step(shR.step(sr))
		sq := kl*kl + kr*kr
		hopSum += sq
		totalSum += sq
		hopCount++
		if hopCount == hopFrames {
			subEnergies = append(subEnergies, hopSum)
			hopSum = 0
			hopCount = 0
		}
	}

	absThresh := math.Pow(10.0, (-70.0+0.691)/10.0)
	integrated, ok := gatedIntegratedLoudness(subEnergies, totalSum, totalFrames, absThresh)
	if !ok {
		return LoudnessMetrics{}
	}

	tpDB := -120.0
	if peak > 0 {
		tpDB = 20.0 * math.Log10(peak)
	}
	return LoudnessMetrics{
		Finite:         true,
		IntegratedLUFS: integrated,
		TruePeakDBTP:   tpDB,
		LRA:            loudnessRange(subEnergies, absThresh),
	}
}

func gatedIntegratedLoudness(subEnergies []float64, totalSum float64, totalFrames int, absThresh float64) (float64, bool) {
	if len(subEnergies) < 4 {
		z := totalSum / float64(totalFrames)
		if z <= absThresh {
			return 0, false
		}
		return -0.691 + 10.0*math.Log10(z), true
	}

	const blockFrames = 19200.0
	blockZ := make([]float64, 0, len(subEnergies)-3)
	var absSum float64
	for i := 0; i+3 < len(subEnergies); i++ {
		z := (subEnergies[i] + subEnergies[i+1] + subEnergies[i+2] + subEnergies[i+3]) / blockFrames
		if z > absThresh {
			blockZ = append(blockZ, z)
			absSum += z
		}
	}
	if len(blockZ) == 0 {
		return 0, false
	}

	meanAbs := absSum / float64(len(blockZ))
	relThresh := meanAbs * 0.1
	var relSum float64
	var relCount int
	for _, z := range blockZ {
		if z > relThresh {
			relSum += z
			relCount++
		}
	}
	if relCount == 0 {
		return 0, false
	}
	return -0.691 + 10.0*math.Log10(relSum/float64(relCount)), true
}

func loudnessRange(subEnergies []float64, absThresh float64) float64 {
	if len(subEnergies) < 30 {
		return 0
	}
	const shortFrames = 144000.0
	var window float64
	for i := range 30 {
		window += subEnergies[i]
	}
	shortZ := make([]float64, 0, len(subEnergies)-29)
	var absSum float64
	for i := 0; i+29 < len(subEnergies); i++ {
		if i > 0 {
			window += subEnergies[i+29] - subEnergies[i-1]
		}
		z := window / shortFrames
		if z > absThresh {
			shortZ = append(shortZ, z)
			absSum += z
		}
	}
	if len(shortZ) < 2 {
		return 0
	}

	relThresh := (absSum / float64(len(shortZ))) * 0.01
	gated := make([]float64, 0, len(shortZ))
	for _, z := range shortZ {
		if z > relThresh {
			gated = append(gated, -0.691+10.0*math.Log10(z))
		}
	}
	if len(gated) < 2 {
		return 0
	}
	slices.Sort(gated)
	lowIdx := int(math.Floor(0.10 * float64(len(gated)-1)))
	highIdx := int(math.Floor(0.95 * float64(len(gated)-1)))
	return gated[highIdx] - gated[lowIdx]
}

func NormalizePCM48kStereo(pcm []byte, targetLUFS, targetTPDB float64) {
	m := MeasureLoudnessPCM48kStereo(pcm)
	if !m.Finite {
		return
	}
	gain := math.Pow(10.0, (targetLUFS-m.IntegratedLUFS)/20.0)
	ceiling := math.Pow(10.0, targetTPDB/20.0)
	knee := ceiling * 0.90
	headroom := ceiling - knee

	const invScale = 1.0 / 32768.0
	for off := 0; off+1 < len(pcm); off += 2 {
		s := float64(int16(binary.LittleEndian.Uint16(pcm[off:off+2]))) * invScale * gain //nolint:gosec // G115: PCM s16le bit reinterpretation
		absS := math.Abs(s)
		if absS > knee {
			limited := knee + headroom*math.Tanh((absS-knee)/headroom)
			if s < 0 {
				s = -limited
			} else {
				s = limited
			}
		}
		v := math.Round(s * 32768.0)
		if v > 32767 {
			v = 32767
		} else if v < -32768 {
			v = -32768
		}
		binary.LittleEndian.PutUint16(pcm[off:off+2], uint16(int16(v))) //nolint:gosec // G115: clamped to int16 range for PCM s16le
	}
}
