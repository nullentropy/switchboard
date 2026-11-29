#!/bin/sh
# Records the docs page's clips and intro into docs/video. Needs ffmpeg (libx264, libvpx-vp9), cwebp and Google Chrome.
# term has no frame capture, so this builds it from the caution module with scripts/record.patch applied.
set -eu
cd "$(dirname "$0")/.."
out=${1:-docs/video}
chrome=${CHROME:-/Applications/Google Chrome.app/Contents/MacOS/Google Chrome}
rate=25
mkdir -p "$out"
work=$(mktemp -d)
trap 'pkill -f "$work/switchboard" 2>/dev/null; pkill -f "$work/tokenproxy" 2>/dev/null; rm -rf "$work"' EXIT
go build -p 4 -o "$work/switchboard" .
go build -o "$work/tokenproxy" ./scripts/tokenproxy
cp -R "$(go list -m -f '{{.Dir}}' github.com/nullentropy/caution)" "$work/caution"
chmod -R u+w "$work/caution"
patch -s -d "$work/caution" -p1 <scripts/record.patch
(cd "$work/caution" && go build -p 4 -o "$work/term" ./cmd/term)
port=$((20000 + $$ % 10000))

# Each recording gets a fresh demo server, because the demo's timeline runs from server start.
# The theme is set in Settings first; the server keeps it for the recording that follows.
# -addr only accepts connections carrying the token the server prints, and term can't send it, so term goes through tokenproxy.
serve() {
	pkill -f "$work/switchboard" 2>/dev/null || true
	pkill -f "$work/tokenproxy" 2>/dev/null || true
	port=$((port + 1))
	"$work/switchboard" -demo -addr "127.0.0.1:$port" >>"$work/server.log" 2>&1 &
	sleep 1
	t=""
	for _ in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15; do
		t=$(grep -o "http://127.0.0.1:$port/?token=[0-9a-f]*" "$work/server.log" | tail -1)
		[ -n "$t" ] && break
		sleep 0.2
	done
	"$work/tokenproxy" -listen "127.0.0.1:$((port + 100))" -target "$t" 2>>"$work/server.log" &
	sleep 0.3
	url="ws://127.0.0.1:$((port + 100))/ws"
	"$work/term" -url "$url" -shot "$work/theme.png" -w 1440 -h 900 -settle 3400 \
		-clicks "menu:2@1200;key:cmd+2@1600;570,399@2100;1113,773@2600" >/dev/null
}

record() {
	serve
	mkdir -p "$work/$1"
	"$work/term" -url "$url" -shot "$work/$1.png" -w 1440 -h 900 -settle "$2" \
		-frames "$work/$1" -rate $rate -clicks "$3" >/dev/null
}

frame() { echo $(($1 * rate / 1000)); }

web() {
	name=$1
	shift
	vf="scale=1440:900:flags=area:out_color_matrix=bt709:out_range=tv,format=yuv420p"
	tags="-colorspace bt709 -color_primaries bt709 -color_trc bt709"
	ffmpeg -y -v error "$@" -vf "$vf" $tags -an -c:v libx264 -preset veryslow -crf 27 -tune animation \
		-movflags +faststart "$out/$name.mp4"
	ffmpeg -y -v error "$@" -vf "$vf" $tags -an -c:v libvpx-vp9 -b:v 0 -crf 40 -row-mt 1 -deadline good -cpu-used 1 \
		"$out/$name.webm"
	echo "$name: mp4 $(($(wc -c <"$out/$name.mp4") / 1024)) KB, webm $(($(wc -c <"$out/$name.webm") / 1024)) KB"
}

clip() {
	web "$1" -framerate $rate -start_number "$(frame "$2")" -t "$(echo "$3 $2" | awk '{ print ($1 - $2) / 1000 }')" -i "$work/$1/%05d.png"
	cwebp -quiet -q 80 -resize 1440 900 "$work/$1/$(printf %05d "$(frame "$4")").png" -o "$out/$1.webp"
}

typing() {
	printf %s "$1" | awk -v t="$2" '{ for (i = 1; i <= length($0); i += 2) printf "%stype:%s@%d", (i > 1 ? ";" : ""), substr($0, i, 2), t + (i - 1) * 35 }'
}

shoot() {
	perl -e 'alarm 60; exec @ARGV' "$chrome" --headless=new --user-data-dir="$work/chrome" --no-first-run --no-default-browser-check \
		--hide-scrollbars --force-device-scale-factor="$2" --window-size=1440,900 \
		--default-background-color=00000000 --virtual-time-budget=3000 \
		--screenshot="$work/card-$1.png" "file://$PWD/scripts/intro.html#$1" 2>/dev/null
}

record board 30000 "key:cmd+y@7500;key:cmd+y@19000"
record swarm 14500 "400,872@1000;$(typing "Speed up CI: cache the Go modules, split the tests into four shards, and drop the duplicate lint step." 1600);key:Enter@5600;237,99@11200"
record changes 16000 "250,321@700;1034,73@2000;349,184@3600;1402,146@7500;944,589@9000"
record interface 14500 "menu:2@1000;key:cmd+2@1400;1010,610@1800;943,666@2500;1113,773@3300;menu:2@6000;892,399@7500;1113,773@8300;menu:2@10000;1053,399@11500;1113,773@12300"

clip board 16500 29500 18000
clip swarm 500 14500 12500
clip changes 600 15600 6000
clip interface 600 14500 5000

for c in terminals title end; do shoot $c 2; done
for c in problem1 problem2 board approve swarm why critique reshape; do shoot $c 1; done

# The intro is cut from the recordings above. Each segment is a zoompan over the 2x frames, so zooms stay sharp,
# eased between two framings from second A to B, with captions faded in over it.
graph="$work/intro.graph"
: >"$graph"
inputs="" n=0 k=0 segs=""
seg() {
	src=$1 from=$2 ms=$3 cap=$5
	set -- $4
	a=$1 b=$2 z0=$3 z1=$4 x0=$(($5 * 2)) y0=$(($6 * 2)) x1=$(($7 * 2)) y1=$(($8 * 2))
	dur=$(echo "$ms" | awk '{ print $1 / 1000 }')
	if [ -d "$work/$src" ]; then
		inputs="$inputs -framerate $rate -start_number $(frame "$from") -t $dur -i $work/$src/%05d.png"
	else
		inputs="$inputs -loop 1 -framerate $rate -t $dur -i $work/card-$src.png"
	fi
	e="(clip((in/$rate-$a)/($b-$a),0,1))"
	s="($e*$e*(3-2*$e))"
	printf "[%d:v]format=rgb24,zoompan=z='%s+(%s-%s)*%s':x='clip(%s+(%s-%s)*%s-iw/zoom/2,0,iw-iw/zoom)':y='clip(%s+(%s-%s)*%s-ih/zoom/2,0,ih-ih/zoom)':d=1:s=1440x900:fps=%d,setsar=1,format=gbrp[v%d];\n" \
		$n "$z0" "$z1" "$z0" "$s" $x0 $x1 $x0 "$s" $y0 $y1 $y0 "$s" $rate $k >>"$graph"
	n=$((n + 1))
	last="v$k"
	for c in $cap; do
		name=${c%@*} at=$(echo "${c#*@}" | awk '{ print $1 / 1000 }')
		inputs="$inputs -loop 1 -framerate $rate -t $dur -i $work/card-$name.png"
		printf "[%d:v]format=rgba,fade=t=in:st=%s:d=0.4:alpha=1,fade=t=out:st=%s:d=0.35:alpha=1[c%d%s];[%s][c%d%s]overlay=format=gbrp:shortest=1[o%d%s];\n" \
			$n "$at" "$(echo "$dur" | awk '{ print $1 - 0.4 }')" $k "$name" "$last" $k "$name" $k "$name" >>"$graph"
		n=$((n + 1))
		last="o$k$name"
	done
	segs="$segs[$last]"
	k=$((k + 1))
}

seg terminals 0 3600 "0 3.6 1.0 1.14 720 450 720 330" "problem1@300 problem2@1500"
seg title 0 2400 "0 2.4 1.0 1.05 720 450 720 450" ""
seg board 1500 3500 "0 3.5 1.2 1.0 720 560 720 450" "board@400"
seg board 5000 4500 "0 1 1.0 1.0 720 450 720 450" "approve@300"
seg swarm 1400 8400 "4.4 7.4 1.75 1.0 420 820 720 450" "swarm@400"
seg changes 3900 3400 "0 2.0 1.0 1.7 720 450 996 215" "why@900"
seg changes 8000 6600 "2.6 5.6 1.23 1.23 855 450 855 534" "critique@400"
seg interface 1200 4800 "0 1 1.0 1.0 720 450 720 450" "reshape@2000"
seg end 0 3600 "0 3.6 1.0 1.04 720 450 720 450" ""
printf "%sconcat=n=%d:v=1:a=0[out]\n" "$segs" $k >>"$graph"
ffmpeg -y -v error $inputs -/filter_complex "$graph" -map "[out]" -c:v ffv1 "$work/intro.mkv"
web intro -i "$work/intro.mkv"
ffmpeg -y -v error -ss 5.0 -i "$work/intro.mkv" -frames:v 1 "$work/intro-poster.png"
cwebp -quiet -q 80 "$work/intro-poster.png" -o "$out/intro.webp"
