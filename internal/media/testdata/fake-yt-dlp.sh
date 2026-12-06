#!/bin/sh
# Test stand-in for yt-dlp (see internal/media/*_test.go). The behaviour is
# chosen by the video id at the end of the last argument, because the app gives
# yt-dlp a scrubbed environment. The working directory is the job's temp dir
# (<audio dir>/.tmp/<job>), which the app deletes afterwards; files meant for the
# test go in its parent, addressed absolutely so they survive that.
[ "$1" = "--version" ] && { echo "2099.01.01"; exit 0; }

out=$(cd .. && pwd)
for last; do :; done
echo run >> "$out/runs"

case "$last" in
*AAAAAAAAAAA) # success
    echo "audio" > audio.m4a ;;
*BBBBBBBBBBB) # rejected by --break-match-filters
    echo "[download] too long (rejected by --break-match-filters)"; exit 101 ;;
*CCCCCCCCCCC) # exit 0 but no file (max-filesize skips quietly)
    echo "[download] File is larger than max-filesize" ;;
*DDDDDDDDDDD) # transient failure
    echo "ERROR: HTTP Error 429: Too Many Requests" >&2; exit 1 ;;
*EEEEEEEEEEE) # hangs, with a child that would outlive a plain kill
    sh -c "sleep 1; echo alive > '$out/grandchild-survived'" &
    sleep 30 ;;
*FFFFFFFFFFF) # takes a moment, then succeeds
    sleep 1; echo "audio" > audio.m4a ;;
*) echo "fake-yt-dlp: unexpected url $last" >&2; exit 2 ;;
esac
