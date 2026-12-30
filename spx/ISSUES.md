# Known Issues — portree

These entries concern files that no Node of this tree owns.

## The privacy guard can pass without scanning added lines

`.githooks/public_guard.py` takes the path of each file from the lines of `git show` that begin with `+++ b/`. Added lines without such a path are not scanned, and the check reports no finding:

- With Git's default `core.quotePath`, Git writes the name of a file with non-ASCII letters in quotes, so every added line of that file is skipped.
- With `diff.noprefix=true`, the whole diff is skipped.
- An added line that begins with two plus signs and a space looks like a file header. It is skipped, and so are the added lines after it in that file.

**Workaround:** leave `diff.noprefix` unset, and check each commit for such file names and lines.

**Fix sketch:** the script is a copy of a shared template, so the fix belongs in the template. Call Git with `core.quotePath=false` and fixed prefixes, and read file headers only outside a hunk.

## The privacy guard refuses ordinary lines about worktrees

The rule `user_or_host` in `.githooks/public_guard.py` matches every line that begins with `worktree` and then `:` or `=`, in any letter case. New Go lines such as `Worktree: branch,` or `worktree := path` therefore fail the check, and no allowlist covers this rule.

**Workaround:** write the line in another form where the code stays as clear.

**Fix sketch:** limit the rule in the template to metadata lines, or add an allowlist for it.
