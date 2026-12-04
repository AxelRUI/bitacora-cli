#!/bin/sh
# Instalador de bita, el CLI de Bitácora.
#
#   curl -fsSL https://raw.githubusercontent.com/MothyLag/bitacora-cli/main/install.sh | sh
#
# Opciones (flags o variables de entorno):
#   --version vX.Y.Z   BITA_VERSION       versión a instalar (por defecto, la última)
#   --dir <ruta>       BITA_INSTALL_DIR   dónde instalar (por defecto ~/.local/bin)
#
# Ejemplo: curl -fsSL .../install.sh | sh -s -- --version v1.2.0 --dir /usr/local/bin
#
# Descarga el binario de las releases de GitHub, verifica su SHA-256 contra
# checksums.txt y lo instala. No usa sudo: si el directorio no es escribible,
# te dice cómo seguir.
set -eu

REPO="MothyLag/bitacora-cli"
VERSION="${BITA_VERSION:-latest}"
INSTALL_DIR="${BITA_INSTALL_DIR:-$HOME/.local/bin}"
# Base of the release downloads; overridable to test or use a mirror.
RELEASES_URL="${BITA_RELEASES_URL:-https://github.com/$REPO/releases}"
API_URL="https://api.github.com/repos/$REPO/releases/latest"

usage() {
	cat <<'USAGE'
Instala bita, el CLI de Bitácora.

  curl -fsSL https://raw.githubusercontent.com/MothyLag/bitacora-cli/main/install.sh | sh

Opciones (flags o variables de entorno):
  --version vX.Y.Z   BITA_VERSION       versión a instalar (por defecto, la última)
  --dir <ruta>       BITA_INSTALL_DIR   dónde instalar (por defecto ~/.local/bin)
USAGE
}

say() { printf '%s\n' "$*"; }
warn() { printf '⚠ %s\n' "$*" >&2; }
die() {
	printf 'bita install: %s\n' "$*" >&2
	exit 1
}

while [ $# -gt 0 ]; do
	case "$1" in
	--version) [ $# -ge 2 ] || die "--version necesita un valor"; VERSION="$2"; shift 2 ;;
	--version=*) VERSION="${1#*=}"; shift ;;
	--dir) [ $# -ge 2 ] || die "--dir necesita un valor"; INSTALL_DIR="$2"; shift 2 ;;
	--dir=*) INSTALL_DIR="${1#*=}"; shift ;;
	-h | --help) usage; exit 0 ;;
	*) die "opción desconocida: $1 (usa --version o --dir)" ;;
	esac
done

# --- download helpers ---------------------------------------------------------

if command -v curl >/dev/null 2>&1; then
	fetch() { curl -fsSL --proto '=https,file' --retry 3 -o "$2" "$1"; }
	fetch_stdout() { curl -fsSL --proto '=https,file' --retry 3 "$1"; }
elif command -v wget >/dev/null 2>&1; then
	fetch() { wget -q -O "$2" "$1"; }
	fetch_stdout() { wget -q -O - "$1"; }
else
	die "se necesita curl o wget"
fi

sha256() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | cut -d' ' -f1
	elif command -v shasum >/dev/null 2>&1; then
		shasum -a 256 "$1" | cut -d' ' -f1
	else
		die "se necesita sha256sum o shasum para verificar la descarga"
	fi
}

# --- platform -----------------------------------------------------------------

case "$(uname -s)" in
Linux) os=linux ;;
Darwin) os=darwin ;;
*) die "sistema $(uname -s) no soportado por este instalador (linux y macOS; en Windows usa install.ps1)" ;;
esac
case "$(uname -m)" in
x86_64 | amd64) arch=amd64 ;;
aarch64 | arm64) arch=arm64 ;;
*) die "arquitectura $(uname -m) no soportada (amd64 y arm64)" ;;
esac

# --- version ------------------------------------------------------------------

if [ "$VERSION" = latest ]; then
	release="$(fetch_stdout "$API_URL")" || die "no se pudo consultar la última versión en GitHub (indica una con --version)"
	VERSION="$(printf '%s\n' "$release" | sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1)"
	[ -n "$VERSION" ] || die "no se encontró ninguna release publicada en $REPO"
fi
case "$VERSION" in
v*) tag="$VERSION" ;;
*) tag="v$VERSION" ;;
esac
case "$tag" in
v[0-9]*.[0-9]*.[0-9]*) ;;
*) die "versión '$VERSION' inválida: usa vX.Y.Z" ;;
esac

asset="bita_${tag#v}_${os}_${arch}.tar.gz"

# --- download and verify ------------------------------------------------------

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT INT TERM

say "Descargando bita $tag ($os/$arch)…"
fetch "$RELEASES_URL/download/$tag/$asset" "$tmp/$asset" ||
	die "no se pudo descargar $asset; ¿existe la release $tag?"
fetch "$RELEASES_URL/download/$tag/checksums.txt" "$tmp/checksums.txt" ||
	die "no se pudo descargar checksums.txt de la release $tag"

expected="$(awk -v f="$asset" '$2 == f || $2 == "*" f { print $1 }' "$tmp/checksums.txt")"
[ -n "$expected" ] || die "checksums.txt no incluye $asset"
actual="$(sha256 "$tmp/$asset")"
[ "$expected" = "$actual" ] || die "la suma SHA-256 de $asset no coincide (esperada $expected, obtenida $actual); no se instaló nada"

tar -xzf "$tmp/$asset" -C "$tmp" bita || die "el archivo $asset está dañado"

# --- install ------------------------------------------------------------------

mkdir -p "$INSTALL_DIR" 2>/dev/null || die "no se pudo crear $INSTALL_DIR; elige otro con --dir"
if [ ! -w "$INSTALL_DIR" ]; then
	die "no tienes permiso de escritura en $INSTALL_DIR. Usa otro directorio (--dir ~/.local/bin) o ejecuta el instalador con sudo"
fi
# Copy then rename, so a running bita is never left half-written.
cp "$tmp/bita" "$INSTALL_DIR/.bita.new"
chmod 0755 "$INSTALL_DIR/.bita.new"
mv -f "$INSTALL_DIR/.bita.new" "$INSTALL_DIR/bita"

say "✔ $("$INSTALL_DIR/bita" --version) instalado en $INSTALL_DIR/bita"

case ":$PATH:" in
*":$INSTALL_DIR:"*) ;;
*)
	say ""
	say "$INSTALL_DIR no está en tu PATH. Agrégalo a tu ~/.zshrc o ~/.bashrc:"
	say "  export PATH=\"$INSTALL_DIR:\$PATH\""
	;;
esac
if ! command -v git >/dev/null 2>&1; then
	say ""
	warn "bita necesita git instalado y en el PATH."
fi
say ""
say "Empieza con: bita init   (o bita clone <origen>)"
