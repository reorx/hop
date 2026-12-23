#!/bin/bash
# Takes the screenshots of the documentation, in light and in dark, and puts them
# into docs/images/. They show internal/demo: the real pages with made-up data.
#
#   scripts/docs-shots.sh            all of them, about 20 seconds
#   scripts/docs-shots.sh log edit   only these
#
# Taken again on the same day, they are the same files.
set -euo pipefail
cd "$(dirname "$0")/.."

all=(web member phone link-expired new invited pending new-direct direct offline log edit revoke people access new-person person-added alerts-fail)

# shoot takes one of them. See page and save for how.
shoot() {
  case $1 in
    web) width=1100 page /m/vendor-a; save 900 ;;
    member) me=王工 page /m/relay-1; save ;;
    phone)
      me=王工 width=390 page /; save '' list
      me=王工 width=390 page /m/relay-1; save '' detail
      for theme in light dark; do side_by_side "$theme"; done
      ;;
    link-expired) page '/login#used-already'; save ;;
    new) page /new; save '[name=name]' ;;
    invited) page /m/vendor-c; save ;;
    pending) page /m/vendor-b; save ;;
    new-direct)
      page '/new?how=direct'
      run "set('.side [name=name]', 'cloud-3'), set('[name=address]', 'cloud-3.example.com:2222')"
      ready 'ssh -p 2222 root@cloud-3.example.com'; save '[name=host_key]'
      ;;
    direct) page /m/cloud-1; save '.side dl' ;;
    offline) page /m/cloud-2; save '.week ~ details' ;;
    log) page /log; save 1000 ;;
    edit)
      page '/m/cloud-1?edit=1'
      run "set('.side [name=group]', '现场')"
      ready '王工 也能登录'; save
      ;;
    revoke) page '/m/db-1?ask=revoke'; save '' '' '[data-asking]' ;;
    people) page /people; save '.person:nth-of-type(3)' ;;
    access)
      page '/people/access?name=王工'
      run "click('[name=group][value=现场]')"
      ready 收回并保存; save
      ;;
    new-person) fill_person; save ;;
    person-added)
      fill_person
      run "click('form[action=\"/people/add\"] .acts button.pri')"
      ready 补装; save .done
      ;;
    alerts-fail) demo_flags=-alerts-fail page /; save .row ;;
    *) echo "There is no screenshot named $1. Names: ${all[*]}" >&2 && exit 1 ;;
  esac
}

fill_person() {
  page /people/new
  run "set('[name=name]', 'dave'), set('[name=key]', 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIIk8U5vAVaDCroIsw5xHD3Ro4YYvVshdmBO6T9al6DSR dave@laptop'), click('[name=group][value=供应商]')"
  ready '加入后，dave'
}

for tool in agent-browser:'npm install -g agent-browser && agent-browser install' magick:'brew install imagemagick' mise:'https://mise.jdx.dev'; do
  command -v "${tool%%:*}" >/dev/null || { echo "This needs ${tool%%:*}. To install it: ${tool#*:}" >&2; exit 1; }
done

[[ $# -gt 0 ]] || set -- "${all[@]}"
if [[ $# -gt 1 && -z ${DOCS_SHOTS_PART:-} ]]; then # four at a time, each with a demo and a browser of its own
  parts=(1 2 3 4) running=()
  for part in "${parts[@]}"; do
    names=()
    for ((i = part; i <= $#; i += ${#parts[@]})); do names+=("${!i}"); done
    [[ ${#names[@]} -gt 0 ]] || continue
    DOCS_SHOTS_PART=$part scripts/docs-shots.sh "${names[@]}" &
    running+=($!)
  done
  failed=0
  for pid in "${running[@]}"; do wait "$pid" || failed=1; done
  exit $failed
fi

part=${DOCS_SHOTS_PART:-0}
address=127.0.0.1:$((7398 + part))
out=docs/images
limit=150 # KB
work=$(mktemp -d)
demo_pid=
# Empty date fields are in the language of the browser. macOS wants to hear it in its own way.
export AGENT_BROWSER_ARGS=$'-AppleLanguages\n(zh-CN)\n--lang=zh-CN'
export AGENT_BROWSER_SESSION=hop-docs-shots-$part AGENT_BROWSER_DEFAULT_TIMEOUT=8000

stop_demo() {
  [[ -z $demo_pid ]] || { kill "$demo_pid" && wait "$demo_pid" || true; }
  demo_pid=
}
cleanup() {
  stop_demo
  agent-browser close >/dev/null 2>&1 || true
  rm -rf "${work:?}"
}
trap cleanup EXIT

# js is what the scripts for the pages are made of. cut finds the lowest place above
# y where a picture can end without going through a line of text or a button.
js='
const $ = (at) => document.querySelector(at) ?? (() => { throw new Error("nothing is " + at) })();
const click = (at) => $(at).click();
const set = (at, value) => {
  const e = $(at);
  e.value = value;
  for (const kind of ["input", "change"]) e.dispatchEvent(new Event(kind, { bubbles: true }));
};
const folded = (e) => e.closest("details:not([open])") && !e.closest("summary");
const boxes = () => {
  const things = [...document.querySelectorAll("#app :is(svg,button,.btn,input,select,textarea,.cmd,.choice,.sum,.bell)")];
  const all = things.filter((e) => !folded(e)).map((e) => e.getBoundingClientRect());
  const texts = document.createTreeWalker($("#app"), NodeFilter.SHOW_TEXT);
  for (const range = new Range(); texts.nextNode(); ) {
    const e = texts.currentNode.parentElement;
    if (!texts.currentNode.data.trim() || e.closest("datalist,option") || folded(e)) continue;
    range.selectNodeContents(texts.currentNode);
    all.push(...range.getClientRects());
  }
  return all.filter((r) => r.width && r.height).map((r) => [r.top + scrollY, r.bottom + scrollY]);
};
const cut = (y, room = 7) => {
  const all = boxes();
  for (y = Math.round(y); y > 0; y--) if (!all.some(([top, bottom]) => top < y + room && bottom > y - room)) return y;
  throw new Error("there is no place to cut");
};
const end = () => Math.max(...boxes().map(([, bottom]) => bottom));
'

run() { agent-browser eval "(() => { $js; return ($1) })()" >"$work/answer" || { cat "$work/answer" >&2; exit 1; }; }
ready() { agent-browser wait --text "$1" >/dev/null || { echo "$name: the page does not say: $1" >&2; exit 1; }; }

# page PATH opens a page of a fresh demo, as $me, $width wide.
page() {
  stop_demo
  "$work/demo" -listen $address ${demo_flags:-} >/dev/null &
  demo_pid=$!
  curl -s -o /dev/null --retry 20 --retry-connrefused --retry-delay 1 --max-time 5 "http://$address/healthz"
  kill -0 $demo_pid 2>/dev/null || { echo "The demo does not run. Is something else using $address?" >&2; exit 1; }
  agent-browser set viewport "${width:-700}" 900 2 >/dev/null
  agent-browser set media light reduced-motion >/dev/null
  if [[ $1 != /login* ]]; then
    agent-browser open "http://$address/demo/login?me=${me:-alice}" >/dev/null
    agent-browser wait .top >/dev/null
  else
    agent-browser cookies clear >/dev/null
  fi
  agent-browser open "http://$address$1" >/dev/null
  [[ $1 != /login* ]] || ready 已经失效
  agent-browser wait --fn 'document.fonts.status === "loaded"' >/dev/null
}

# save [END] [PART] [FROM] takes the page in both colors. The picture ends after the
# element END, or above END pixels, or at the end of the page. It begins at the
# element FROM. PART is for pictures that are put together later.
save() {
  local bottom='end() + 24'
  [[ -z ${1:-} ]] || bottom="\$('$1').getBoundingClientRect().bottom + scrollY + 18"
  [[ ! ${1:-} =~ ^[0-9]+$ ]] || bottom=$1
  # The note about the time zone is there because the demo has one of its own.
  run "document.querySelector('.zone')?.setAttribute('hidden', ''), document.activeElement.blur(), scrollTo(0, 0), 0"
  local top=0 height
  [[ -z ${3:-} ]] || top="cut(\$('$3').getBoundingClientRect().top + scrollY - 14)"
  run "((top) => top + ' ' + (Math.min(cut($bottom), document.documentElement.scrollHeight) - top))($top)"
  read -r top height < <(tr -d '"' <"$work/answer")
  for theme in light dark; do
    agent-browser set media $theme reduced-motion >/dev/null
    agent-browser screenshot --full "$work/full.png" >/dev/null
    magick "$work/full.png" -crop "x$((height * 2))+0+$((top * 2))" +repage "$work/$name${2:+-$2}-$theme.png"
    [[ -n ${2:-} ]] || finish $theme
  done
}

side_by_side() {
  local line='#d4d4d4' paper='#ffffff'
  [[ $1 == light ]] || { line='#363636' paper='#0e0e0e'; }
  magick "$work/phone-list-$1.png" "$work/phone-detail-$1.png" -background "$paper" -gravity north \
    -extent "780x%[fx:max(u.h,v.h)]" -bordercolor "$line" -border 2 -bordercolor "$paper" -border 20 +append "$work/phone-$1.png"
  finish "$1"
}

# finish makes the file small, without anything in it that says when it was made.
finish() {
  local file=$out/$name-$1.png
  magick "$work/$name-$1.png" -dither None -colors 96 -strip -define png:exclude-chunks=date,time -define png:compression-level=9 "PNG8:$file"
  local size=$(($(wc -c <"$file") / 1024 + 1))
  echo "$file  $(magick identify -format '%wx%h' "$file")  $size KB"
  ((size <= limit)) || { echo "$file is larger than $limit KB. Show less of the page." >&2; exit 1; }
}

mise exec -- go build -o "$work/demo" ./internal/demo
mkdir -p $out
for name in "$@"; do shoot "$name"; done
