#!/bin/sh
# Takes the pictures of Thunderbird for the guides, in each language. Needs Docker, and 1 GB for it.
set -eu
here=$(cd "$(dirname "$0")" && pwd); out=$here/../../../../docs/guides/pictures
docker build -q -t kothawoc-tb "$here"
docker run -d --name kothawoc-tb --network none -v "$here:/k:ro" kothawoc-tb sleep 3600 >/dev/null
trap 'docker rm -f kothawoc-tb >/dev/null' EXIT
one() {
	docker exec -d kothawoc-tb su u -c "sh /k/run.sh $1 $2"; sleep 10
	docker exec kothawoc-tb python3 /k/pictures.py "$1" "$2"
}
for four in "10:de 11:es-ES 12:fr 13:it" "14:nl 15:ru 16:zh-CN 17:ar" "18:en-US"; do
	for x in $four; do one "${x%%:*}" "${x#*:}" & done; wait
done
for x in de:de es-ES:es fr:fr it:it nl:nl ru:ru zh-CN:zh ar:ar en-US:.; do
	mkdir -p "$out/${x#*:}"
	for n in mail groups chat calendars ldap; do
		docker exec kothawoc-tb cat "/tmp/out/${x%%:*}/thunderbird-$n.png" | convert png:- -quality 85 "$out/${x#*:}/thunderbird-$n.webp"
	done
done
