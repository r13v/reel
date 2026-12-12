package provider

import "strings"

type Spec struct {
	Name         string
	KeyEnv       string
	ModelEnv     string
	BaseURLEnv   string
	ExampleModel string
}

func (s Spec) Cloud() bool { return s.KeyEnv != "" }

func (s Spec) HasBaseURL() bool { return s.BaseURLEnv != "" }

var All = []Spec{
	{Name: "gemini", KeyEnv: "GEMINI_API_KEY", ModelEnv: "GEMINI_TTS_MODEL", ExampleModel: "gemini-3.8-flash-tts"},
	{Name: "openai", KeyEnv: "OPENAI_API_KEY", ModelEnv: "OPENAI_TTS_MODEL", BaseURLEnv: "OPENAI_BASE_URL", ExampleModel: "gpt-4o-mini-tts"},
	{Name: "elevenlabs", KeyEnv: "ELEVENLABS_API_KEY", ModelEnv: "ELEVENLABS_MODEL", ExampleModel: "eleven_multilingual_v2"},
	{Name: "say"},
	{Name: "espeak"},
}

func Lookup(name string) (Spec, bool) {
	for _, s := range All {
		if s.Name == name {
			return s, true
		}
	}
	return Spec{}, false
}

func LookupCloud(name string) (Spec, bool) {
	s, ok := Lookup(name)
	return s, ok && s.Cloud()
}

func Names(filter func(Spec) bool) []string {
	var names []string
	for _, s := range All {
		if filter == nil || filter(s) {
			names = append(names, s.Name)
		}
	}
	return names
}

func CloudNames(sep string) string {
	return strings.Join(Names(Spec.Cloud), sep)
}

func BaseURLNames() string {
	return strings.Join(Names(Spec.HasBaseURL), ", ")
}
