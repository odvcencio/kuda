class Kuda < Formula
  desc "Pure-Kuda native systems programming language compiler, checker, formatter, and LSP server"
  homepage "https://github.com/odvcencio/kuda"
  version "0.26.1"
  license "MIT"

  on_macos do
    on_arm do
      url "https://github.com/odvcencio/kuda/releases/download/v0.26.1/kuda-selfhost-darwin-arm64.tar.gz"
      sha256 "3dba4b34b4e36b6d297a99a16a3ba3b56fdbb26d0cac6ddd060c9aaecfa8cdec"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/odvcencio/kuda/releases/download/v0.26.1/kuda-selfhost-linux-arm64.tar.gz"
      sha256 "e3ba0b328f9665a3dc287d47c0daf96d5e3ce45cfdb8f73de3f348a015153657"
    end

    on_intel do
      url "https://github.com/odvcencio/kuda/releases/download/v0.26.1/kuda-selfhost-linux-amd64.tar.gz"
      sha256 "c89d49985fe8c0e305d2579895e31651ed23bda699f7de605b9f8363a187238d"
    end
  end

  def install
    bin.install "bin/kuda"
  end

  test do
    assert_match version.to_s, shell_output("#{bin}/kuda version")
  end
end
