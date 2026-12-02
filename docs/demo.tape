# Renders the README demo: run `vhs docs/demo.tape` from the repo root.
# Runs in a throwaway HOME and CLAUDE_CONFIG_DIR under /tmp, and the shell exits if that setup fails.

Output docs/demo.gif

Require ccc

Set Shell "bash"
Set FontSize 18
Set Width 1200
Set Height 680
Set Padding 24
Set Theme "Catppuccin Mocha"
Set TypingSpeed 40ms

Env CCC_NO_SELF_UPDATE "1"

Hide
Type@5ms "export HOME=/tmp/ccc-demo CLAUDE_CONFIG_DIR=/tmp/ccc-demo/.claude && rm -rf /tmp/ccc-demo && mkdir -p ~/claude-config/global/skills/pr-review ~/claude-config/global/agents && cd ~/claude-config/global || exit 1"
Enter
Type@5ms "{ echo '# CLAUDE.md'; echo; echo '@CODING_STYLE.md'; echo; echo '- Never read .env files.'; echo '- Run the tests before you commit.'; } > CLAUDE.md"
Enter
Type@5ms "{ echo '## Coding style'; echo; echo '- Arrow functions only.'; } > CODING_STYLE.md"
Enter
Type@5ms "{ echo '---'; echo 'name: pr-review'; echo 'description: Review a pull request'; echo '---'; } > skills/pr-review/SKILL.md"
Enter
Type@5ms "{ echo '---'; echo 'name: code-reviewer'; echo 'description: Review a diff for bugs'; echo '---'; } > agents/code-reviewer.md"
Enter
Type "cd ~ && clear"
Enter
Show

Type "ccc update --global --from ~/claude-config"
Sleep 500ms
Enter
Sleep 3s

Hide
Type "clear"
Enter
Show

Type "echo '- Always answer in French.' >> ~/.claude/CLAUDE.md"
Sleep 500ms
Enter
Sleep 1s

Type "ccc update --global"
Sleep 500ms
Enter
Sleep 3s

Type "n"
Sleep 500ms
Enter
Sleep 4s
