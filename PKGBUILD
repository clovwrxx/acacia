pkgname=acacia
pkgver=0.3.0
pkgrel=1
pkgdesc="Minimalist TUI lyrics display synced to MPRIS playback"
arch=("x86_64" "aarch64")
url="https://github.com/clovwrxx/acacia"
license=("MIT")
depends=("playerctl")
makedepends=("go")
source=("git+https://github.com/clovwrxx/acacia.git")
sha256sums=("SKIP")

build() {
  cd "$srcdir/acacia"
  export CGO_ENABLED=0
  go build -trimpath -ldflags="-s -w" -o acacia .
}

package() {
  cd "$srcdir/acacia"
  install -Dm755 acacia "$pkgdir/usr/bin/acacia"
  install -Dm644 LICENSE "$pkgdir/usr/share/licenses/$pkgname/LICENSE"
}
