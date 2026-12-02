#!/usr/bin/env python3
"""Collect notices from the Go binaries and production npm dependency tree."""
from collections import defaultdict
from pathlib import Path
import json
import os
import subprocess

root = Path(__file__).resolve().parents[1]
os.chdir(root)
go = os.getenv("GO") or (str(root / ".tools/go/bin/go") if (root / ".tools/go/bin/go").is_file() else "go")
env = dict(os.environ)
env.setdefault("GOMODCACHE", str(root / ".cache/go-mod"))
env.setdefault("GOCACHE", str(root / ".cache/go-build"))
texts = defaultdict(set)
inventory = {}

def add(label, directory, override=None):
    files = sorted(p for p in directory.iterdir()
                   if p.is_file() and p.name.lower().startswith(("license", "notice", "copying", "copyright")))
    if not files and override:
        files = [override]
    if not files:
        raise SystemExit("Review the missing license for " + label)
    for file in files:
        texts[file.read_text(encoding="utf-8", errors="replace").rstrip()].add(label)

golibs = subprocess.check_output(
    [go, "list", "-deps", "-f", "{{with .Module}}{{.Path}}|{{.Version}}|{{.Dir}}{{end}}", "./cmd/..."],
    text=True, env=env,
)
for line in sorted(set(golibs.splitlines())):
    if not line:
        continue
    name, version, path = line.split("|", 2)
    if name != "chronos":
        add(f"{name} {version}", Path(path))
goroot = subprocess.check_output([go, "env", "GOROOT"], text=True, env=env).strip()
add("Go standard library", Path(goroot))

nodepkgs = subprocess.check_output(
    ["npm", "--prefix", "web", "ls", "--omit=dev", "--all", "--parseable"], text=True
)
for line in sorted(set(nodepkgs.splitlines())):
    path = Path(line)
    if path == root / "web":
        continue
    metadata = json.loads((path / "package.json").read_text())
    name = metadata["name"]
    label = f"{name} {metadata['version']}"
    inventory[label] = metadata.get("license", "See notice text")
    fallback = root / "licenses/react-remove-scroll-bar.LICENSE" if name == "react-remove-scroll-bar" else None
    add(label, path, fallback)

with (root / "THIRD_PARTY_NOTICES.md").open("w") as report:
    report.write("# Third-party notices\n\n")
    report.write("This inventory includes the Go binaries, their linked dependencies and the production browser dependency tree. ")
    report.write("Geist and IBM Plex Mono are distributed under the SIL Open Font License. ")
    report.write("Local PostgreSQL and development toolchains are distributed separately by their respective projects.\n\n")
    report.write("The `react-remove-scroll-bar` package declares MIT and the repository includes its upstream license. ")
    report.write("[Upstream license](https://github.com/theKashey/react-remove-scroll-bar/blob/master/LICENSE)\n\n")
    report.write("## Browser dependency inventory\n\n")
    for label, license_text in sorted(inventory.items()):
        report.write(f"- {label} · {license_text}\n")
    report.write("\n## License and notice text\n")
    for content, labels in sorted(texts.items(), key=lambda item: sorted(item[1])):
        report.write("\nIncluded in " + ", ".join(sorted(labels)) + "\n\n")
        report.write("````text\n" + content + "\n````\n")
