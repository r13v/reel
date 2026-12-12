# Working With the User

Ask only questions whose answer changes the video. Stop at most twice per video: for the plan and for the script. Decide all other points yourself and list them in one line.

## Non-Interactive Runs

A run is non-interactive when one of these is true:

- The `CI` environment variable is set.
- The host cannot get a reply from the user (for example, a headless `claude -p` run).
- The user told you to proceed without questions.

In a non-interactive run:

1. Do not stop for questions. Take each recommended option.
2. Select the voice: `voice.provider` from the scene; if not set, a cloud provider that `reel status` shows as `ready`; if none, `say` or `espeak` when `reel status` shows it as `ready`.
3. List the decisions you took in the final output (for example, the PR comment, the job log, or the chat reply).

## Stop 1: Plan

If the user did not say what the video must show, ask only that and wait for the reply.

Read the PR, feature, or task and run `reel status`. Then send one message with at most two questions:

- **Video angle.** Ask only when the change can be shown in really different ways. Give 2–3 options that differ in what the viewer sees: for example, before → after on one real flow, a tour of each new control, a bug reproduction and then the fix, with or without a `diff` slide. For each option, give one line: what the viewer sees and the approximate length.
- **Voice.** Ask only when `reel status` shows a cloud provider as `ready`:
  - **A: Local only** (`say`/`espeak`). Free, robotic.
  - **B: Local draft, then cloud.** The user reviews the script and pacing with the free voice; the cloud voice is paid for once. Recommend B for a new scene.
  - **C: Cloud only.** One pass. Recommend C for a scene that the user already reviewed.

  If no cloud provider is `ready`, do not ask. Use `say` or `espeak` (whichever is `ready`) and tell the user in one line that `reel config set gemini` gives a better voice.

After the questions, list your defaults in one line. Use this format:

```md
❓ **Q1 — Video angle**: <the decision>

- **A: <option>**: <what the viewer sees, ~length>
- **B: <option>**: <what the viewer sees, ~length>

➡️ **Recommend A**: <the reason for this video>

---

❓ **Q2 — Voice**: ...

I will take: <defaults, e.g. narration in English, chapters Intro/Before/After>. Reply "ok" to accept all recommendations, or name an option.
```

Ask in the chat, not with a host question tool. A question tool shortens the options and hides the reason for the recommendation. A reply of "ok" or "yes" accepts all recommendations and defaults.

## Stop 2: Script Review

1. Write the scene. Check it with `reel preview`.
2. For voice option B, set `voice.provider` to `say` or `espeak` and run `reel record`. For the final record, set the cloud provider and its `voice`.
3. Show the script as a numbered list with one line per beat: the chapter, the `say` text, and the action on screen. Give the path to `scene.yaml` and to the draft `video.mp4`, if it exists.
4. Wait for the reply. The user can accept, send beat numbers with new text, or edit `scene.yaml` directly. "ok" means: record the final version.
5. Read `scene.yaml` again before the final `reel record`. The user can have changed it.
