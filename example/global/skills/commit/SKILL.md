---
name: commit
description: Commits the staged changes with a Conventional Commits message. Use when the user asks to commit or types /commit.
---

1. Run `git diff --cached`. If nothing is staged, show `git status` and ask what to stage.
2. Pick the type from what the diff does: `feat` for something new a user can do, `fix` for a bug, and `docs`, `test`, `refactor`, `chore` or `ci` for the rest. Add `!` after the type when the change breaks existing use.
3. Write a lowercase subject of 72 characters at most, without a final period, that says what changed. Add a body only when the reason isn't clear from the diff.
4. Commit with `git commit -m`, then show `git log -1 --stat`.
