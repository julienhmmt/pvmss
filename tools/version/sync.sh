#!/usr/bin/env bash
# Single source of truth for the current PVMSS version.
#
# VERSION (repo root) holds the version. Default mode rewrites every spot in
# SPOTS to match it. --check lists each spot that does not match and exits 1.
# --set X.Y.Z writes VERSION, then rewrites. --files lists the files with spots.
#
# Each spot is "file|perl regex". The version is the text matched after \K and
# before the lookahead, so only the digits change. Historical text (CHANGELOG,
# upgrade notes, screenshot file names) is deliberately not listed.
# PVMSS_VERSION_ROOT overrides the repo root (used by test-sync.sh).
set -euo pipefail

ROOT="${PVMSS_VERSION_ROOT:-$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)}"
VERSION_FILE="$ROOT/VERSION"
SEMVER='^[0-9]+\.[0-9]+\.[0-9]+$'

SPOTS=(
	'server/cmd/pvmss/main.go|appVersion = "\K[0-9][0-9.]*(?=")'
	'web/package.json|(?m)^\t"version": "\K[0-9][0-9.]*(?=")'
	'helm/Chart.yaml|(?m)^version: \K[0-9][0-9.]*(?=$)'
	'helm/Chart.yaml|(?m)^appVersion: "\K[0-9][0-9.]*(?=")'
	'helm/Chart.yaml|jhmmt/pvmss:\K[0-9][0-9.]*'
	'helm/README.md|--version \K[0-9][0-9.]*'
	'README.md|jhmmt/pvmss:\K[0-9][0-9.]*'
	'README.md|\*\*PVMSS \K[0-9][0-9.]*(?=\*\*)'
	'README.fr.md|jhmmt/pvmss:\K[0-9][0-9.]*'
	'README.fr.md|\*\*PVMSS \K[0-9][0-9.]*(?=\*\*)'
	'README.docker-hub.md|jhmmt/pvmss:\K[0-9][0-9.]*'
	'README.docker-hub.fr.md|jhmmt/pvmss:\K[0-9][0-9.]*'
	'docker-compose.example.yml|jhmmt/pvmss:\K[0-9][0-9.]*'
	'deployment-pvmss.yaml|jhmmt/pvmss:\K[0-9][0-9.]*'
	'docs/tls.md|jhmmt/pvmss:\K[0-9][0-9.]*'
	'docs/configuration.md|For \K[0-9][0-9.]*(?=, use one replica)'
	'docs/lxc.md|pvmss/v\K[0-9][0-9.]*(?=/tools/lxc/)'
	'docs/lxc.md|For example \x60v\K[0-9][0-9.]*(?=\x60)'
	'docs/lxc.md|pvmss-\K[0-9][0-9.]*(?=-linux-)'
	'tools/dist/INSTALL.md|Replace \x60\K[0-9][0-9.]*(?=\x60 with your version)'
	'tools/dist/INSTALL.md|pvmss-\K[0-9][0-9.]*(?=-linux-)'
	'tools/lxc/pvmss-lxc.sh|e\.g\. v\K[0-9][0-9.]*(?= \(default)'
	'tools/lxc/pvmss-lxc.sh|must look like v\K[0-9][0-9.]*(?=")'
	'tools/lxc/test-dry-run.sh|pvmss-\K[0-9][0-9.]*(?=-linux-)'
	'tools/lxc/test-dry-run.sh|--version v\K[0-9][0-9.]*'
	'tools/lxc/test-dry-run.sh|(?m)--version \K[0-9][0-9.]*(?=$)'
)

# Runs with SPOT_FILE, SPOT_RE, PVMSS_VER and SPOT_MODE (write or check).
read -r -d '' SPOT_PERL <<'PERL' || true
use strict;
use warnings;

my ($file, $re, $version, $mode) = @ENV{qw(SPOT_FILE SPOT_RE PVMSS_VER SPOT_MODE)};
open my $in, '<', $file or die "$file: $!\n";
my $text = do { local $/; <$in> };
close $in;

my @found = ($text =~ /$re/g);
die "$file: no version spot matches /$re/\n" unless @found;

if ($mode eq 'write') {
	(my $new = $text) =~ s/$re/$version/g;
	if ($new ne $text) {
		open my $out, '>', $file or die "$file: $!\n";
		print {$out} $new;
		close $out or die "$file: $!\n";
	}
	exit 0;
}

my %seen;
my @stale = grep { $_ ne $version && !$seen{$_}++ } @found;
die "$file: found @stale, expected $version\n" if @stale;
PERL

die() { echo "sync.sh: $*" >&2; exit 1; }

read_version() {
	[[ -f $VERSION_FILE ]] || die "missing $VERSION_FILE"
	VERSION=$(<"$VERSION_FILE")
	[[ $VERSION =~ $SEMVER ]] || die "VERSION must be X.Y.Z, got '$VERSION'"
}

# Rewrites or checks one spot. Perl names the file and the problem on failure.
run_spot() {
	local file=$1 re=$2
	SPOT_FILE="$ROOT/$file" SPOT_RE="$re" PVMSS_VER="$VERSION" SPOT_MODE="$MODE" \
		perl -e "$SPOT_PERL"
}

sync_all() {
	local spot status=0
	for spot in "${SPOTS[@]}"; do
		run_spot "${spot%%|*}" "${spot#*|}" || status=1
	done
	return "$status"
}

MODE="write"
case "${1:-}" in
	'') ;;
	--check) MODE=check ;;
	--set)
		[[ $# -eq 2 ]] || die "usage: $0 --set X.Y.Z"
		[[ $2 =~ $SEMVER ]] || die "VERSION must be X.Y.Z, got '$2'"
		printf '%s\n' "$2" >"$VERSION_FILE"
		;;
	--files)
		for spot in "${SPOTS[@]}"; do printf '%s\n' "${spot%%|*}"; done | sort -u
		exit 0
		;;
	*) die "usage: $0 [--check | --set X.Y.Z | --files]" ;;
esac

read_version
if sync_all; then
	[[ $MODE == check ]] && echo "version $VERSION: every spot matches"
	exit 0
fi
[[ $MODE == check ]] && exit 1
die "some spots could not be rewritten (see above)"
