#!/bin/sh
# publish.sh FOLDER  puts what "make website" made into FOLDER, a clone of the public
# repository of the website, and commits it there. It does not push.
set -eu
site=$(realpath "$1"); cd "$(dirname "$0")/../../bin/website"
[ -d "$site/.git" ] && [ -e index.html ] && [ -e shots/en/feed.webp ] || { echo 'run "make website" first, and give the clone of its repository' >&2; exit 1; }
cd "$site"
git rm -rq --ignore-unmatch .
cp -r "$OLDPWD/." .
cat >README.md <<'R'
# The website of Kothawoc

https://kothawoc.github.io

These pages are made by a program, so changes to them here get lost. The program that makes them, and
the place for reports, is https://github.com/kothawoc/kothawoc.
R
git add -A
git diff --cached --quiet && { echo 'nothing has changed'; exit; }
git commit -qm "${2:-Update the pages}" && git log --oneline | head -1
