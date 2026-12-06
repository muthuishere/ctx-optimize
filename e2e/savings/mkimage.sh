#!/usr/bin/env bash
# Builds screen.png: a 2400x1500 desktop screenshot with a small error dialog in the middle (the text is ~22px after a 1024px shrink).
# Usage: mkimage.sh <out.png>
set -e
F=/System/Library/Fonts/Supplemental/Arial.ttf
magick -size 2400x1500 gradient:'#34496e-#1b2236' \
  -fill '#f4f4f6' -draw 'roundrectangle 650,450 1750,1010 18,18' \
  -fill '#b3261e' -draw 'rectangle 650,450 1750,540' \
  -font $F -fill white -pointsize 40 -annotate +690+510 'Deployment Manager - Error' \
  -fill '#222222' -pointsize 40 -annotate +700+640 'Cannot reach the registry mirror.' \
  -fill '#222222' -pointsize 40 -annotate +700+710 'Error code: E-4172  (region eu-west-3)' \
  -fill '#555555' -pointsize 34 -annotate +700+780 'Timed out after 30 s. Retry or check your network.' \
  -fill '#dddddd' -draw 'roundrectangle 1450,900 1700,980 10,10' -fill '#222222' -pointsize 38 -annotate +1520+952 'Retry' \
  -fill '#9aa5bd' -pointsize 30 -annotate +60+1440 'Mon 6 Dec  13:24     Build 4821     user: deploy-bot' \
  "$1"
