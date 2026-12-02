#!/usr/bin/env python3
"""Adds up release downloads per platform and writes them into README.md.

Run by .github/workflows/download-stats.yml. The badges go between the
<!-- DOWNLOADS:START --> and <!-- DOWNLOADS:END --> markers in the README.
"""
import json
import os
import re
import sys
import urllib.request

REPO = os.environ.get("GITHUB_REPOSITORY", "muhammedaslan34/dsync")
README = os.path.join(os.path.dirname(__file__), "..", "README.md")

# (label, badge colour, simple-icons logo, logo colour, file-name test)
PLATFORMS = [
    ("Windows", "0078D6", "windows", "white", lambda n: "windows" in n),
    ("macOS", "000000", "apple", "white", lambda n: "macos" in n or n.endswith(".dmg")),
    ("Linux", "FCC624", "linux", "black", lambda n: "linux" in n and n.endswith(".tar.gz")),
    ("Arch Linux", "1793D1", "archlinux", "white", lambda n: ".pkg.tar" in n),
    ("Android", "3DDC84", "android", "white", lambda n: "android" in n or n.endswith(".apk")),
    ("iOS", "000000", "ios", "white", lambda n: "ios" in n or n.endswith(".ipa")),
]


def releases():
    headers = {"Accept": "application/vnd.github+json"}
    token = os.environ.get("GITHUB_TOKEN")
    if token:
        headers["Authorization"] = f"Bearer {token}"
    page = 1
    while True:
        url = f"https://api.github.com/repos/{REPO}/releases?per_page=100&page={page}"
        with urllib.request.urlopen(urllib.request.Request(url, headers=headers)) as r:
            batch = json.load(r)
        if not batch:
            return
        yield from batch
        page += 1


def badge(label, count, colour, logo, logo_colour):
    text = label.replace(" ", "%20").replace("-", "--")
    src = (f"https://img.shields.io/badge/{text}-{count:,}%20downloads-{colour}"
           f"?style=for-the-badge&logo={logo}&logoColor={logo_colour}")
    href = f"https://github.com/{REPO}/releases/latest"
    return f'  <a href="{href}"><img alt="{label}: {count:,} downloads" src="{src}"></a>'


def main():
    counts = {p[0]: 0 for p in PLATFORMS}
    for rel in releases():
        for asset in rel.get("assets", []):
            name = asset["name"].lower()
            for label, *_, test in PLATFORMS:
                if test(name):
                    counts[label] += asset["download_count"]
                    break

    order = sorted(PLATFORMS, key=lambda p: -counts[p[0]])
    lines = [badge(l, counts[l], c, logo, lc) for l, c, logo, lc, _ in order]
    block = ("<!-- DOWNLOADS:START - updated automatically, do not edit -->\n"
             '<p align="center">\n' + "\n".join(lines) + "\n</p>\n"
             "<!-- DOWNLOADS:END -->")

    with open(README, encoding="utf-8") as f:
        text = f.read()
    new, n = re.subn(r"<!-- DOWNLOADS:START.*?<!-- DOWNLOADS:END -->", block, text, flags=re.S)
    if n != 1:
        sys.exit("README.md has no DOWNLOADS markers")
    if new != text:
        with open(README, "w", encoding="utf-8") as f:
            f.write(new)
    print(json.dumps(counts))


if __name__ == "__main__":
    main()
