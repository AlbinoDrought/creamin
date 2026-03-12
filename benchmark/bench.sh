#!/bin/sh

set -xe

siege -b -t 1m -j https://creamy-videos.example.localhost > results.json
