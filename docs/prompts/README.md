# How to use these prompts with GitHub Copilot (VS Code)

1. Open Copilot Chat, switch to **Agent** mode, pick the strongest model available to you.
2. For each stage, in order: open a **new chat**, paste the prompt file's contents, let it run, approve tool calls.
3. After it finishes: run the "Verify yourself" commands, read the diff, `git commit` (the prompt tells Copilot to commit, check it did), and only then go to the next stage.
4. If Copilot drifts or hits an error loop, don't argue: start a new chat, paste the same prompt, and add "Resume: the repo already contains X; continue from Y".
5. You must be able to explain every algorithm in the demo. After each stage, read the doc comments Copilot wrote on the algorithms and ask it "explain this to me like I am new to Go" about anything unclear.

Order: 00 → 01 → 02 → 03 → 04 → 05 → 06 → 07 → 08. Stages 01–03 form the thin slice: do not skip ahead.
Every prompt assumes `.github/copilot-instructions.md` and `docs/SPEC.md` exist and are authoritative.
