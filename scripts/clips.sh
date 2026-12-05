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
		-record "$work/$1" -rate $rate -clicks "$3" >/dev/null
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

# Each answer clicks Answer on the top card, the first option, Answer in the dialog, then back to the wall.
record wall 30000 "1335,207@7000;710,428@7700;985,614@8400;297,72@9100;1335,207@19000;710,428@19800;985,614@20500;297,72@21200"
record swarm 14500 "400,872@1000;$(typing "Speed up CI: cache the Go modules, split the tests into four shards, and drop the duplicate lint step." 1600);key:Enter@5600;237,99@11200"
record changes 17000 "250,321@700;1034,73@2000;349,184@3600;1402,146@7500;550,451@8500;520,506@9100;944,588@9800"
record interface 14500 "menu:2@1000;key:cmd+2@1400;1010,610@1800;943,666@2500;1113,773@3300;menu:2@6000;892,399@7500;1113,773@8300;menu:2@10000;1053,399@11500;1113,773@12300"

clip wall 16500 29500 18000
clip swarm 500 14500 12500
clip changes 600 15600 6000
clip interface 600 14500 5000

for c in terminals title end; do shoot $c 2; done
for c in problem1 problem2 wall approve swarm why critique reshape click; do shoot $c 1; done

# The intro is cut from the recordings above. Each segment is a zoompan over the 2x frames, so zooms stay sharp.
# The camera is a list of keyframes, second:zoom:x:y in 1x pixels, eased between with smoothstep.
# Cards overlay as name@in or name@in-out in ms, or name@in-out:x,y to centre the card on that output point.
# An optional last argument dips the segment through the background colour at that ms, to hide an instant view switch.
graph="$work/intro.graph"
: >"$graph"
fade=800
bg=0x111317
inputs="" n=0 k=0 joins=""
camera() {
	awk -v r=$rate -v c=$1 -v m=$2 -v cam="$3" 'BEGIN {
		n = split(cam, K, " ")
		for (i = 1; i <= n; i++) { split(K[i], f, ":"); t[i] = f[1]; v[i] = f[c] * m }
		e = v[n]
		for (i = n - 1; i >= 1; i--) {
			u = "clip((in/" r "-" t[i] ")/" (t[i+1] - t[i]) ",0,1)"
			e = "if(lt(in/" r "," t[i+1] ")," v[i] "+(" v[i+1] - v[i] ")*" u "*" u "*(3-2*" u ")," e ")"
		}
		print e
	}'
}
seg() {
	src=$1 from=$2 ms=$3 cam=$4 cap=$5 join=${6:-fade} dip=${7:-}
	dur=$(echo "$ms" | awk '{ print $1 / 1000 }')
	gone=$(echo "$ms" | awk '{ print ($1 - 400) / 1000 }')
	[ "$join" = cut ] || gone=$(echo "$ms $fade" | awk '{ print ($1 - $2 - 350) / 1000 }')
	if [ -d "$work/$src" ]; then
		inputs="$inputs -framerate $rate -start_number $(frame "$from") -t $dur -i $work/$src/%05d.png"
	else
		inputs="$inputs -loop 1 -framerate $rate -t $dur -i $work/card-$src.png"
	fi
	printf "[%d:v]format=rgb24,zoompan=z='%s':x='clip(%s-iw/zoom/2,0,iw-iw/zoom)':y='clip(%s-ih/zoom/2,0,ih-ih/zoom)':d=1:s=1440x900:fps=%d,setsar=1,format=gbrp[v%d];\n" \
		$n "$(camera 2 1 "$cam")" "$(camera 3 2 "$cam")" "$(camera 4 2 "$cam")" $rate $k >>"$graph"
	n=$((n + 1))
	last="v$k"
	if [ -n "$dip" ]; then
		printf "color=c=%s:s=1440x900:r=%d:d=%s,format=rgba,fade=t=in:st=%s:d=0.2:alpha=1,fade=t=out:st=%s:d=0.25:alpha=1[d%d];[%s][d%d]overlay=format=gbrp:shortest=1[w%d];\n" \
			$bg $rate "$dur" "$(echo "$dip" | awk '{ print ($1 - 200) / 1000 }')" "$(echo "$dip" | awk '{ print $1 / 1000 }')" $k "$last" $k $k >>"$graph"
		last="w$k"
	fi
	c=0
	for spec in $cap; do
		name=${spec%%@*} when=${spec#*@} at=${when%%:*} px=0 py=0
		case $when in *:*) xy=${when#*:} px=$((${xy%,*} - 720)) py=$((${xy#*,} - 450)) ;; esac
		until=$gone
		case $at in *-*) until=$(echo "${at#*-}" | awk '{ print $1 / 1000 }') at=${at%-*} ;; esac
		at=$(echo "$at" | awk '{ print $1 / 1000 }')
		fin=0.4 fout=0.35
		[ "$name" = click ] && fin=0.15 fout=0.25
		inputs="$inputs -loop 1 -framerate $rate -t $dur -i $work/card-$name.png"
		printf "[%d:v]format=rgba,fade=t=in:st=%s:d=%s:alpha=1,fade=t=out:st=%s:d=%s:alpha=1[c%d_%d];[%s][c%d_%d]overlay=x=%d:y=%d:format=gbrp:shortest=1[o%d_%d];\n" \
			$n "$at" $fin "$until" $fout $k $c "$last" $k $c $px $py $k $c >>"$graph"
		n=$((n + 1))
		last="o${k}_$c"
		c=$((c + 1))
	done
	printf "[%s]settb=1/%d[s%d];\n" "$last" $rate $k >>"$graph"
	joins="$joins $join:$ms"
	k=$((k + 1))
}

# Segments that fade into the next run $fade ms longer than they show alone, so the crossfade takes nothing from them.
# The wall pair is one stretch of one recording, so it is cut. The interface segment can't run longer: Settings opens again at 6s.
# The changes segment is one shot from the note to the critique's reply. Its click rings sit on Discuss, the role
# picker, Critique and Start as the camera frames them, so they move if those keyframes do. Start switches the
# view to the conversation about 160ms after its click, under the dip.
seg terminals 0 4000 "0:1.0:720:450 3.2:1.14:720:330" "problem1@300 problem2@1500"
seg title 0 2200 "0:1.0:720:450 1.4:1.05:720:450" ""
seg wall 1500 3500 "0:1.2:720:560 3.5:1.0:720:450" "wall@400" cut
seg wall 5000 5300 "0:1.0:720:450" "approve@300"
seg swarm 1400 8700 "4.4:1.75:420:820 7.4:1.0:720:450" "swarm@400"
seg changes 3900 13100 "0:1.0:720:450 2.0:1.7:996:215 2.5:1.7:996:215 3.5:1.45:944:310 3.8:1.45:944:310 4.5:1.4:720:400 6.2:1.4:720:400 7.2:1.23:855:450 9.4:1.23:855:450 10.4:1.23:855:534" \
	"why@900-3300 click@3250-3600:1386,212 critique@4400 click@4250-4600:482,521 click@4850-5200:440,598 click@5550-5900:1033,713" fade 6060
seg interface 1200 4800 "0:1.0:720:450" "reshape@1600"
seg end 0 3600 "0:1.0:720:450 3.6:1.04:720:450" ""
acc=s0 t=0 i=0
for j in $joins; do
	[ $i -eq 0 ] && { t=${j#*:}; i=1; prevjoin=${j%:*}; continue; }
	if [ "$prevjoin" = cut ]; then
		printf "[%s][s%d]concat=n=2:v=1:a=0,settb=1/%d[j%d];\n" $acc $i $rate $i >>"$graph"
		t=$((t + ${j#*:}))
	else
		printf "[%s][s%d]xfade=transition=fade:duration=%s:offset=%s[j%d];\n" $acc $i "$(echo $fade | awk '{ print $1 / 1000 }')" "$(echo "$t $fade" | awk '{ print ($1 - $2) / 1000 }')" $i >>"$graph"
		t=$((t - fade + ${j#*:}))
	fi
	acc=j$i prevjoin=${j%:*} i=$((i + 1))
done
printf "[%s]null[out]\n" $acc >>"$graph"
ffmpeg -y -v error $inputs -/filter_complex "$graph" -map "[out]" -c:v ffv1 "$work/intro.mkv"
web intro -i "$work/intro.mkv"
ffmpeg -y -v error -ss 4.2 -i "$work/intro.mkv" -frames:v 1 "$work/intro-poster.png"
cwebp -quiet -q 80 "$work/intro-poster.png" -o "$out/intro.webp"
