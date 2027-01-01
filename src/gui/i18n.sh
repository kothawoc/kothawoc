#!/bin/sh
# Brings new and changed texts of the window into the translations. Those that are
# still "unfinished" there appear in English. For a new language: update.sh pt
cd "$(dirname "$0")" || exit
[ -n "$1" ] && set -- "i18n/personalsync_$1.ts"
PATH=$PATH:/usr/lib/qt6/bin lupdate -locations none -no-obsolete qml *.cpp -ts i18n/*.ts "$@"
