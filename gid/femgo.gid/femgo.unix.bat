#!/bin/sh
# Linux and macOS. GiD calls it with: $1 the project name, $2 the project folder, $3 the problemtype folder.
# OutputFile: $2/$1.log
# ErrorFile: $2/$1.err

rm -f "$2/$1.err" "$2/$1.post.res" "$2/$1.post.msh" "$2/$1.summary"
FEMGO=`cat "$2/$1.femgo-path"`
"$FEMGO" gid "$2/$1" > "$2/$1.log" 2> "$2/$1.err"
