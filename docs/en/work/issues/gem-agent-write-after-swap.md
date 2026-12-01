**Title:** A file write judged as an ordinary project file can land in .git/hooks or .claude when a directory on the way is swapped for a link before it runs

**Repository:** nlink-jp/gem-agent (found at 1cbbb21)

## What happens

`write_file` and `edit_file` are judged on their path before they run: `risk.Classify` resolves the path (a link named `notes.md` pointing at `AGENTS.md` is judged as `AGENTS.md`) and decides the tier. The approval prompt, the model tier and the pre-tool hooks run after that judgment. The write itself happens later, in `replaceFile` (`internal/tools/tools.go`), which walks the path again from the root: `root.MkdirAll`, `root.Lstat(rel)`, `root.OpenFile(tmp)` and `root.Rename(tmp, rel)` each resolve every directory component anew. `os.Root` keeps the write inside the project, but not inside the directory that was judged.

If a directory on the way is replaced by a relative symbolic link between the judgment and the write, the write lands where the link leads. A write judged as `x/pre-commit` (an ordinary project file, Safe) lands in `.git/hooks/pre-commit`, which `persistentTarget` would have blocked; one judged as `x/settings.json` lands in `.claude/settings.json`, which is OperatorOnly. The write lane's profile does not stop this: the file tools run in gem-agent's own process, outside the sandbox.

Who can make the swap: a shell command's child that leaves its process group (`nohup … &`, `setsid`) outlives the call — the group is killed only on a cancel (`hardenExec`) — and can replace the directory a few seconds later, while the next file write waits for its approval or for the model tier. Under auto-approval both calls can run without asking; in the ordinary mode both are asked, and the approval of the write names `x/pre-commit`, not the hook it becomes. A hook planted this way runs outside the sandbox at the operator's next `git commit`.

Confirmed by reading the code: `replaceFile` is the same as nagent's before its fix. In nagent, a write judged as an ordinary file with the directory swapped for a link to `.git/hooks`, `.claude` or one of nagent's own places landed in each (measured).

## Asked

Please make the write land where it was judged. nagent's fix (design §12.7, "the write is judged again where it lands"): `replaceFile` opens the deepest existing directory on the way once (`root.OpenRoot(dir + "/.")`, one component at a time) and does everything after inside that open directory — the directories still missing, the temporary file, the mode, the rename — so the path is walked only once. The missing directories are made after the decision, each inside the one held and checked to be the one just made: `root.MkdirAll` before the decision walks the path by name, and in nagent it made a directory inside `.git/hooks` through a swapped link even for a write it then refused (measured). Before writing, it reads that directory's real path back from the kernel (`F_GETPATH` on the open directory, spelled from the registry's root) and runs the same decision on it; the write is refused when the landing is judged more strictly than the call was, or when it is a file only the operator may write (or none may) and is not the file the call was judged to write. A call abandoned (cancelled) while it was judged writes nothing.
