# Voices by Provider

- `gemini`: multilingual prebuilt voices (`Kore`, `Puck`, `Charon`, `Fenrir`, `Aoede`, `Zephyr`, `Leda`, `Orus`) speak the language of `say` automatically; models include `gemini-3.8-flash-tts` and `gemini-3.8-flash-lite-tts`.
- `openai`: `alloy`, `ash`, `coral`, `echo`, `fable`, `nova`, `onyx`, `sage`, `shimmer` (or server-specific voices when using a custom `baseUrl` such as Kokoro).
- `elevenlabs`: set `voice` to a voice ID from your account and pair it with a multilingual model (for example `eleven_multilingual_v2`).
- `say`: macOS system voices; list installed voices with `say -v '?'` (omit `voice` to use the system default).
- `espeak`: `espeak-ng` voices (for example `en`, `ru`); list installed voices with `espeak-ng --voices` (omit `voice` to use the default).
