#!/usr/bin/env python3
"""Asks https://osv.dev about known weaknesses in the Rust libraries of Tor, and in the
changed copies in third_party/, which "govulncheck" does not see. Ends with 1 if there
are any. Notices that a library is no longer looked after are only shown."""
import json, os, re, sys, tomllib, urllib.request

os.chdir(os.path.join(os.path.dirname(os.path.abspath(__file__)), ".."))

# Looked at, and nothing can or has to be done for now.
ACCEPTED = {
    "RUSTSEC-2026-0387": "crypto-bigint: only in Cargo.lock, not in what is built",
    "RUSTSEC-2023-0071": "rsa: Arti has no newer one. Clients of Tor only check RSA signatures, without a secret",
    "GHSA-c38w-74pg-36hr": "the same as the one before",
    "RUSTSEC-2026-0459": "SQLite: Arti has no newer one. Needs somebody who can change Tor's own files on the device",
}

def ask(path, data=None):
    body = json.dumps(data).encode() if data else None
    with urllib.request.urlopen(urllib.request.Request("https://api.osv.dev/v1/" + path, body), timeout=60) as r:
        return json.load(r)

with open("third_party/go-arti/rust/arti-ffi/Cargo.lock", "rb") as f:
    l = [("crates.io", p["name"], p["version"]) for p in tomllib.load(f)["package"] if "source" in p]
with open("src/go.mod") as f:
    mod = f.read()
for name in re.findall(r"^replace (\S+) =>", mod, re.M):
    version = re.search(r"^\s*(?:require )?" + re.escape(name) + r" v(\S+)", mod, re.M)[1]
    l.append(("Go", name, version))

bad = False
for i in range(0, len(l), 500):
    part = l[i : i + 500]
    answers = ask("querybatch", {"queries": [{"package": {"ecosystem": e, "name": n}, "version": v} for e, n, v in part]})["results"]
    for (_, n, v), a in zip(part, answers, strict=True):
        for x in a.get("vulns", []):
            d = ask("vulns/" + x["id"])
            if "withdrawn" in d:
                continue
            notice = next((s for s in (y.get("database_specific", {}).get("informational") for y in d.get("affected", [])) if s), None)
            known = ACCEPTED.get(x["id"])
            bad |= not (notice or known)
            print(f"{'notice ' if notice else 'known  ' if known else 'WEAK   '} {n} {v}: {x['id']} {known or d.get('summary', '')}")
print(len(l), "libraries asked about")
sys.exit(bad)
