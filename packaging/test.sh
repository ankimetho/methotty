#!/bin/sh
set -eu
make=$1
version=$2
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

check_install() {
    test -x "$1/bin/methotty"
    "$1/bin/methotty" --version
    desktop=$1/share/applications/methotty.desktop
    icon=$1/share/icons/hicolor/scalable/apps/methotty.svg
    desktop-file-validate "$desktop"
    grep -qx 'Exec=methotty' "$desktop"
    grep -qx 'Icon=methotty' "$desktop"
    grep -qx 'StartupWMClass=MethoTTY' "$desktop"
    grep -qx 'Terminal=false' "$desktop"
    xmllint --noout "$icon"
    cmp packaging/methotty.svg "$icon"
}

stage="$work/staged install"
"$make" install DESTDIR="$stage" PREFIX=/opt/methotty
check_install "$stage/opt/methotty"
touch "$stage/opt/methotty/bin/unrelated"
"$make" uninstall DESTDIR="$stage" PREFIX=/opt/methotty
test "$(find "$stage" -type f)" = "$stage/opt/methotty/bin/unrelated"

"$make" deb VERSION="$version" DEB_DIR="$work/packages"
set -- "$work"/packages/*.deb
test "$#" -eq 1
test "$(dpkg-deb -f "$1" Package)" = methotty
test "$(dpkg-deb -f "$1" Version)" = "$version"
test "$(dpkg-deb -f "$1" Architecture)" = "$(dpkg --print-architecture)"
depends=$(dpkg-deb -f "$1" Depends)
for lib in libc6 libx11-6 libwayland-client0 libwayland-cursor0 libxkbcommon0; do
    echo "$depends" | grep -qw "$lib"
done
dpkg-deb -c "$1" > "$work/contents"
awk '$2 != "root/root" { exit 1 }' "$work/contents"
dpkg-deb -x "$1" "$work/extracted"
check_install "$work/extracted/usr"
