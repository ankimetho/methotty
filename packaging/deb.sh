#!/bin/sh
set -eu
umask 022
make=$1
version=$2
out=$3

dpkg --validate-version "$version"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
root=$work/methotty
"$make" install DESTDIR="$root" PREFIX=/usr BINDIR=/usr/bin DATADIR=/usr/share

doc=$root/usr/share/doc/methotty
install -Dm644 config.example.ini "$doc/config.example.ini"
install -Dm644 LICENSE "$doc/copyright"
install -Dm644 -t "$doc/fonts" platform/fonts/assets/OFL.txt platform/fonts/assets/licenses/*.txt

# Keep dpkg's control files and generated substvars outside the source tree.
mkdir "$work/debian" "$root/DEBIAN"
cp packaging/debian/control "$work/debian/"
cat > "$work/debian/changelog" <<EOF
methotty ($version) unstable; urgency=medium

  * Local build.

 -- MethoTTY contributors <methotty@example.invalid>  $(date -R)
EOF
(
    cd "$work"
    dpkg-shlibdeps methotty/usr/bin/methotty
    grep -q '^shlibs:Depends=.' debian/substvars
    dpkg-gencontrol -Pmethotty
)
mkdir -p "$out"
dpkg-deb --root-owner-group --build "$root" "$out/"
