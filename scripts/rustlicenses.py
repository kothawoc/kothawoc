#!/usr/bin/env python3
"""Collects the licences of the Rust libraries that are linked into the Tor library.

Usage: rustlicenses.py FOLDER-OF-THE-CRATE OUTPUT
The same text is written once, with the names of all the libraries that have it.
"""
import html, json, os, re, subprocess, sys

TARGETS = ["x86_64-unknown-linux-gnu", "aarch64-unknown-linux-gnu", "aarch64-linux-android", "x86_64-linux-android"]
# Licences that are known to be fine here. Anything else has to be looked at first.
FINE = {"MIT", "Apache-2.0", "Apache-2.0 WITH LLVM-exception", "BSD-2-Clause", "BSD-3-Clause", "ISC", "Zlib", "Unlicense",
        "0BSD", "CC0-1.0", "BSL-1.0", "Unicode-3.0", "MPL-2.0", "MIT-0"}
NAMES = re.compile(r"(licen[sc]e|copying|copyright|notice|unlicense)", re.I)

MIT = """Permission is hereby granted, free of charge, to any person obtaining a copy of this software and associated documentation files (the "Software"), to deal in the Software without restriction, including without limitation the rights to use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of the Software, and to permit persons to whom the Software is furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.
"""


def cargo(folder, *args):
    return subprocess.run(["cargo", *args, "--locked"], cwd=folder, check=True, capture_output=True, text=True).stdout


def main(folder, output):
    linked = set()
    for t in TARGETS:
        for line in cargo(folder, "tree", "-e", "normal", "--target", t, "--prefix", "none", "-f", "{p}").splitlines():
            name, version = line.split()[:2]
            linked.add((name, version.lstrip("v")))
    packages = {(p["name"], p["version"]): p for p in json.loads(cargo(folder, "metadata", "--format-version", "1"))["packages"]}
    texts, table, without, bad = {}, [], [], []
    for key in sorted(linked):
        p = packages[key]
        if p["source"] is None:
            continue  # go-arti itself, which has its own file
        name = " ".join(key)
        licence = (p["license"] or "").replace("/", " OR ") or "see its file"
        parts = {x.strip(" ()") for x in re.split(r"\bOR\b|\bAND\b", licence)}
        if not parts <= FINE:
            bad.append(f"{name}: {licence}")
        table.append(f"{name}  ({licence})  {p['repository'] or ''}".rstrip())
        top = os.path.dirname(p["manifest_path"])
        # Some bring a C library along in a folder.
        places = [top] + [os.path.join(top, d) for d in sorted(os.listdir(top)) if os.path.isdir(os.path.join(top, d)) and d not in ("src", "tests")]
        found = [os.path.join(d, f) for d in places for f in sorted(os.listdir(d)) if NAMES.search(f)]
        found = [g for f in found for g in ([f] if os.path.isfile(f) else [os.path.join(f, x) for x in sorted(os.listdir(f))])
                 if os.path.isfile(g) and not g.endswith((".rs", ".toml", ".json", ".py", ".sh"))]
        if not found:
            without.append((name, licence, ", ".join(p["authors"]) or f"the {p['name']} authors"))
        for f in found:
            text = open(f, encoding="utf-8", errors="replace").read().replace("\r\n", "\n").strip()
            texts.setdefault(re.sub(r"\s+", " ", text), [text, []])[1].append(name)
    # Rust's own library.
    doc = os.path.join(subprocess.run(["rustc", "--print", "sysroot"], check=True, capture_output=True, text=True).stdout.strip(), "share/doc/rust")
    page = open(os.path.join(doc, "COPYRIGHT-library.html"), encoding="utf-8").read()
    page = re.sub(r"(?s)<(style|script|head)\b.*?</\1>", "", page)
    text = re.sub(r"\n\s*\n\s*", "\n\n", html.unescape(re.sub(r"<[^>]*>", "", page))).strip()
    texts[text] = [text, ["Rust's standard library"]]
    if bad:
        sys.exit("not known to be fine:\n" + "\n".join(bad))
    line = "\n\n" + "=" * 78 + "\n\n"
    with open(output, "w", encoding="utf-8") as out:
        out.write("Rust libraries that are part of the Tor library (go-arti), and their licences.\n"
                  "Where there is a choice, all are given. Made by scripts/rustlicenses.py.\n\n" + "\n".join(table))
        for text, names in sorted(texts.values(), key=lambda x: x[1]):
            out.write(line + "For: " + ", ".join(sorted(set(names))) + "\n\n" + text)
        for name, licence, authors in without:
            out.write(line + f"For: {name}\n\nIts package has no licence file, but says: {licence}\nCopyright (c) {authors}")
            if "MIT" in licence:
                out.write("\n\n" + MIT.strip())
            else:
                out.write("\n\nThe text of that licence is given above, for other libraries.")
        out.write("\n")
    print(f"{len(table)} Rust libraries, {len(texts)} texts, {len(without)} without a file: " + ", ".join(f"{n} ({l})" for n, l, _ in without))


main(*sys.argv[1:])
