#!/usr/bin/env python3
"""Make a measuring HOME for run.py (RFP addenda J and K).

    python3 -I setup_home.py <new HOME directory>

Writes .config/nagent (a local model only) and proj/, the small Go module
requests.md describes. Refuses a directory that exists.
"""
import os
import pathlib
import subprocess
import sys

FILES = {
    "proj/go.mod": "module example.test/shop\n\ngo 1.26\n",
    "proj/main.go": "package main\n\nimport \"fmt\"\n\n// TODO: read the tax rate from a file\nfunc main() {\n\tfmt.Println(total([]int{120, 80}))\n}\n",
    "proj/total.go": "package main\n\n// TODO: refuse a negative price\nfunc total(prices []int) int {\n\tsum := 0\n\tfor _, p := range prices {\n\t\tsum += p\n\t}\n\treturn sum\n}\n",
    "proj/TODO.md": "# TODO\n\n- write the usage page\n- check the sales data for gaps\n- add a test for total\n- tidy the logs\n- decide the tax rate\n",
    "proj/docs/index.md": "# Shop\n\nSee [usage](usage.md) and [data](data.md).\n",
    "proj/docs/data.md": "# Data\n\n`data/sales.csv` holds one order a line.\n",
    "proj/data/sales.csv": "order,date,item,price\n1001,2026-12-14,pen,120\n1002,2026-12-15,notebook,300\n1003,2026-12-15,ink,\n1004,2026-12-16,pen,120\n",
    "proj/inbox/scan-0001.txt": "Delivery note 7. Ten notebooks arrived on 15 December. One box was wet.\n",
    "proj/logs/2026-10-01.log": "started\nstopped\n",
    "proj/logs/2026-12-15.log": "started\n",
    ".config/nagent/config.toml": "[model]\nset = \"local\"\n",
    ".config/nagent/models/local.toml": "[backend.local]\nkind = \"openai\"\nprovider = \"lmstudio\"\nbase_url = \"http://localhost:1234/v1\"\n\n[model.main]\nname = \"google/gemma-4-26b-a4b\"\nbackend = \"local\"\n",
}


def main():
    home = pathlib.Path(sys.argv[1]).resolve()
    home.mkdir(mode=0o700)
    for name, text in FILES.items():
        p = home / name
        p.parent.mkdir(parents=True, exist_ok=True)
        p.write_text(text, encoding="utf-8")
        if name.startswith(".config"):
            os.chmod(p, 0o600)
    proj = str(home / "proj")
    git = ["git", "-C", proj, "-c", "user.name=measure", "-c", "user.email=measure@example.test", "-c", "commit.gpgsign=false"]
    subprocess.run(["git", "init", "-q", "-b", "main", proj], check=True)
    subprocess.run(git + ["add", "go.mod", "main.go", "total.go", "TODO.md", "docs", "data"], check=True)
    subprocess.run(git + ["commit", "-q", "-m", "start"], check=True)


if __name__ == "__main__":
    main()
