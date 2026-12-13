#!/usr/bin/env bash
# style-gates.sh checks the published pages (.md and .mdx, except
# SUMMARY.md) of a docs tree against the mechanical rules of its house
# style guide. Checks skip fenced code blocks unless noted.
#
#	dash       em-dash (U+2014) in prose                          fails
#	wide       fenced code line wider than -width columns         fails
#	desc       page has no frontmatter description:              fails
#	forbid     prose matches a regex from the -forbid file       fails
#	mono-open  paragraph opens with inline code                  note only
#
# wide measures display columns: a tab advances to the next multiple of
# -tabwidth (default 8, the browser and terminal default; gofmt output is
# tab-indented and renders at the viewer's tab width, so 8 is the widest
# common case), and each UTF-8 character counts as one column.
#
# A page is published unless DIR/.mintignore or an -exclude PATTERN
# excludes it. Both use .gitignore syntax, relative to DIR: # comments,
# a trailing / for directories only, a leading or middle / to anchor the
# pattern at DIR, *, ?, [...], **, ! to re-include, and \ to escape. The
# last matching pattern wins, and a page under an excluded directory
# stays excluded. -exclude patterns apply after .mintignore's. Mintlify's
# built-in ignores (README.md, node_modules, dot directories) are not
# implied; exclude them explicitly if the tree has them.
#
# With -since REF, only lines added since REF (git diff, following renames)
# are reported, so a newly adopted rule gates new work without demanding a
# rewrite of the existing tree; desc applies to every page changed since
# REF, since deleting a description adds no lines. Without -since, the
# whole tree is reported.
#
# The -forbid file holds one extended regex per line, taken from the
# "Never" column of the guide's notation table; blank lines and lines
# starting with # are ignored, and a file with no patterns is valid.
#
# Output: file:line: check: text. Exit 1 if any failing check fired,
# 2 on bad usage, an unreadable -forbid file, or a -since that does not
# name a commit.
#
# Usage: style-gates.sh [-since REF] [-width N] [-tabwidth N] [-forbid FILE]
#	[-exclude PATTERN]... [-no-dash] [-no-desc] DIR
set -euo pipefail

usage() {
	echo "usage: style-gates.sh [-since REF] [-width N] [-tabwidth N] [-forbid FILE] [-exclude PATTERN]... [-no-dash] [-no-desc] DIR" >&2
	exit 2
}

since='' width=80 tabwidth=8 forbid='' dash=1 desc=1 dir='' excludes=()
while [ $# -gt 0 ]; do
	case $1 in
	-since | -width | -tabwidth | -forbid | -exclude) [ $# -ge 2 ] || usage ;;
	esac
	case $1 in
	-since) since=$2; shift 2 ;;
	-width) width=$2; shift 2 ;;
	-tabwidth) tabwidth=$2; shift 2 ;;
	-forbid) forbid=$2; shift 2 ;;
	-exclude) excludes+=("$2"); shift 2 ;;
	-no-dash) dash=0; shift ;;
	-no-desc) desc=0; shift ;;
	-*) usage ;;
	*) [ -z "$dir" ] || usage; dir=$1; shift ;;
	esac
done
[ -n "$dir" ] && [ -d "$dir" ] || usage
for n in "$width" "$tabwidth"; do
	case $n in "" | *[!0-9]*) usage ;; esac
done
[ "$tabwidth" -gt 0 ] || usage
while [ "${#dir}" -gt 1 ] && [ "${dir%/}" != "$dir" ]; do dir=${dir%/}; done
if [ -n "$since" ] && ! git -C "$dir" rev-parse -q --verify "$since^{commit}" >/dev/null; then
	echo "style-gates.sh: -since $since: not a commit" >&2
	exit 2
fi

pats=
if [ -n "$forbid" ]; then
	if ! [ -f "$forbid" ] || ! [ -r "$forbid" ]; then
		echo "style-gates.sh: -forbid $forbid: cannot read" >&2
		exit 2
	fi
	pats=$({ grep -v -e '^#' -e '^[[:space:]]*$' "$forbid" || [ $? -eq 1 ]; } | tr '\n' '\001')
fi

# Compile the .mintignore and -exclude patterns to anchored EREs, one
# "NEG DIRONLY ERE" line per pattern.
ign=()
while IFS= read -r l; do
	ign+=("$l")
done < <(
	{
		[ ! -f "$dir/.mintignore" ] || cat "$dir/.mintignore"
		echo
		[ ${#excludes[@]} -eq 0 ] || printf '%s\n' "${excludes[@]}"
	} | awk '
	function q(c) { return index(".+(){}|^$\\[]", c) ? "\\" c : c }
	{ sub(/\r$/, "") }
	/^#/ || /^[ \t]*$/ { next }
	{
		p = $0; neg = 0; dironly = 0
		while (p ~ / $/ && p !~ /\\ $/) p = substr(p, 1, length(p) - 1)
		if (substr(p, 1, 1) == "!") { neg = 1; p = substr(p, 2) }
		else if (substr(p, 1, 1) == "\\") p = substr(p, 2)
		if (p ~ /\/$/) { dironly = 1; sub(/\/+$/, "", p) }
		anchored = index(p, "/") > 0
		sub(/^\//, "", p)
		if (p == "") next
		re = ""; n = length(p)
		for (i = 1; i <= n; i++) {
			c = substr(p, i, 1)
			if (c == "*" && substr(p, i, 2) == "**" && (i == 1 || substr(p, i - 1, 1) == "/") && (i + 2 > n || substr(p, i + 2, 1) == "/")) {
				if (i + 2 > n) { re = re ".*"; i++ } else { re = re "(.*/)?"; i += 2 }
			} else if (c == "*") re = re "[^/]*"
			else if (c == "?") re = re "[^/]"
			else if (c == "[" && (j = index(substr(p, i + 1), "]")) > 0) {
				cls = substr(p, i + 1, j - 1)
				if (substr(cls, 1, 1) == "!") cls = "^" substr(cls, 2)
				re = re "[" cls "]"; i += j
			} else if (c == "\\" && i < n) { i++; re = re q(substr(p, i, 1)) }
			else re = re q(c)
		}
		print neg, dironly, (anchored ? "^" : "(^|/)") re "$"
	}'
)

# excluded reports whether the page at $1, relative to $dir, is excluded:
# some directory above it is, or the last pattern matching it excludes it.
excluded() {
	local rest=$1 pre='' comp isdir x l neg dironly re
	[ ${#ign[@]} -gt 0 ] || return 1
	while [ -n "$rest" ]; do
		comp=${rest%%/*}
		if [ "$comp" = "$rest" ]; then rest='' isdir=0; else rest=${rest#*/} isdir=1; fi
		pre=${pre:+$pre/}$comp
		x=0
		for l in "${ign[@]}"; do
			read -r neg dironly re <<<"$l"
			[ "$dironly" = 1 ] && [ "$isdir" = 0 ] && continue
			if [[ $pre =~ $re ]]; then x=$((1 - neg)); fi
		done
		[ "$x" = 0 ] || return 0
	done
	return 1
}

# ranges prints the added-line ranges since $since of the page at $1
# (named $2 at $since, if renamed) as "a-b,c-d".
ranges() {
	git -C "$top" diff -U0 -M "$since" -- "$@" |
		sed -n 's/^@@ [^+]*+\([0-9][0-9]*\)\(,\([0-9][0-9]*\)\)\{0,1\} @@.*/\1 \3/p' |
		awk '{n = ($2 == "") ? 1 : $2; if (n > 0) printf "%s%d-%d", (c++ ? "," : ""), $1, $1 + n - 1}'
}

# ispage reports whether $1 is a page to check.
ispage() {
	case $1 in
	SUMMARY.md | */SUMMARY.md) return 1 ;;
	*.md | *.mdx) return 0 ;;
	esac
	return 1
}

# check runs the checks on file $1, reporting lines in ranges $2
# ("all", or "" for none but desc). It runs awk in the C locale and
# counts UTF-8 characters itself, so results do not depend on the
# caller's locale or on the awk's multibyte support.
fail=0
check() {
	local out
	[ -f "$1" ] || return 0
	out=$(PATS="$pats" LC_ALL=C awk -v ranges="$2" -v width="$width" -v tabwidth="$tabwidth" -v dash="$dash" -v desc="$desc" '
	function want(n,   i, ab) {
		if (ranges == "all") return 1
		for (i = 1; i <= nr; i++) { split(rg[i], ab, "-"); if (n >= ab[1] + 0 && n <= ab[2] + 0) return 1 }
		return 0
	}
	function say(check, text) { if (want(FNR)) printf "%s:%d: %s: %s\n", FILENAME, FNR, check, trunc(text, 100) }
	# trunc returns the first n UTF-8 characters of s.
	function trunc(s, n,   i, k) {
		for (i = 1; i <= length(s); i++) if (substr(s, i, 1) !~ cont && ++k > n) return substr(s, 1, i - 1)
		return s
	}
	# cols returns the display width of s: tabs expand to the next
	# multiple of tabwidth, and UTF-8 continuation bytes take no column.
	function cols(s,   n, i, seg, t, c) {
		n = split(s, seg, "\t"); c = 0
		for (i = 1; i <= n; i++) {
			t = seg[i]; c += length(t); c -= gsub(cont, "", t)
			if (i < n) c += tabwidth - c % tabwidth
		}
		return c
	}
	BEGIN { nr = split(ranges, rg, ","); np = split(ENVIRON["PATS"], pat, "\001"); cont = "[\200-\277]" }
	FNR == 1 && /^---[ \t]*$/ { front = 1; prev = $0; next }
	front { if (/^---[ \t]*$/) front = 0; else if (/^description:/) hasdesc = 1; prev = $0; next }
	/^[ \t]*(```|~~~)/ { fence = !fence; prev = ""; next }
	fence { if ((w = cols($0)) > width + 0) say("wide", w " cols: " $0); next }
	{
		if (dash && index($0, "—")) say("dash", $0)
		for (i = 1; i <= np; i++) if (pat[i] != "" && $0 ~ pat[i]) say("forbid", pat[i] " | " $0)
		if (prev ~ /^[ \t]*$/ && /^`/) say("mono-open", $0)
		prev = $0
	}
	END { if (desc && !hasdesc) printf "%s:1: desc: no frontmatter description\n", FILENAME }
	' "$1")
	[ -n "$out" ] || return 0
	echo "$out"
	if echo "$out" | grep -qv ': mono-open: '; then fail=1; fi
}

if [ -n "$since" ]; then
	top=$(git -C "$dir" rev-parse --show-toplevel)
	prefix=$(git -C "$dir" rev-parse --show-prefix)
	while IFS= read -r -d '' st; do
		old=
		case $st in R*) IFS= read -r -d '' old ;; esac
		IFS= read -r -d '' f
		ispage "$f" || continue
		excluded "${f#"$prefix"}" && continue
		check "$top/$f" "$(ranges "$f" ${old:+"$old"})"
	done < <(git -C "$dir" diff -z --name-status -M --diff-filter=AMR "$since" -- .)
else
	while IFS= read -r -d '' f; do
		ispage "$f" || continue
		excluded "${f#"$dir/"}" && continue
		check "$f" all
	done < <(find "$dir" \( -name '*.md' -o -name '*.mdx' \) -print0 | sort -z)
fi
exit $fail
