class Kuda < Formula
  desc "Pure-Kuda native systems programming language compiler, checker, formatter, and LSP server"
  homepage "https://github.com/odvcencio/kuda"
  version "0.26.0"
  license "MIT"

  on_macos do
    on_arm do
      url "https://github.com/odvcencio/kuda/releases/download/v0.26.0/kuda-selfhost-darwin-arm64.tar.gz"
      sha256 "0d3c48c4c0dfe9ce321712403e62b5465664614dc085a37f40a0813e26b02df5"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/odvcencio/kuda/releases/download/v0.26.0/kuda-selfhost-linux-arm64.tar.gz"
      sha256 "c10cf175d4d78ee8b4fb97d24cef5a37fcf4616e203c9258cb7bec8e7e63aabd"
    end

    on_intel do
      url "https://github.com/odvcencio/kuda/releases/download/v0.26.0/kuda-selfhost-linux-amd64.tar.gz"
      sha256 "7c7ff105a4a51bc6015e5865ccd8c6adc7241e98a46c71d4929991b7d31c0bb4"
    end
  end

  def install
    bin.install "bin/kuda"
  end

  test do
    assert_match version.to_s, shell_output("#{bin}/kuda version")
  end
end
