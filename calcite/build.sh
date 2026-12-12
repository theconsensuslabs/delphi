#!/bin/sh
# Fetches Calcite's jars and compiles the delphi driver into
# ~/.cache/delphi, where delphi looks for them.
set -eu
cd "$(dirname "$0")"
home="$HOME/.cache/delphi"
mvn -q dependency:copy-dependencies -DoutputDirectory="$home/calcite-lib"
mkdir -p "$home/calcite-classes"
javac -d "$home/calcite-classes" -cp "$home/calcite-lib/*" src/main/java/delphi/Driver.java
