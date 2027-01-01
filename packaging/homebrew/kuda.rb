class Kuda < Formula
  desc "Pure-Kuda native systems programming language compiler, checker, formatter, and LSP server"
  homepage "https://github.com/odvcencio/kuda"
  version "0.25.0"
  license "MIT"

  on_macos do
    on_arm do
      url "https://github.com/odvcencio/kuda/releases/download/v0.25.0/kuda-selfhost-darwin-arm64.tar.gz"
      sha256 "93c86e6ff53eaab5a6d2d5f1dfa25e0e02b2615cfd2d5123fc41c96775a3a07e"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/odvcencio/kuda/releases/download/v0.25.0/kuda-selfhost-linux-arm64.tar.gz"
      sha256 "14441d073c61e2082228e458d227632a2dc1e633efabe3d62ff61f86344040ff"
    end

    on_intel do
      url "https://github.com/odvcencio/kuda/releases/download/v0.25.0/kuda-selfhost-linux-amd64.tar.gz"
      sha256 "3171e80d54df8d7d850e124f67eabb8ef93334c15aabd559335209480d69a7ee"
    end
  end

  def install
    bin.install "bin/kuda"
  end

  test do
    assert_match version.to_s, shell_output("#{bin}/kuda version")
  end
end
