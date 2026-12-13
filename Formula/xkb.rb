class Xkb < Formula
  desc "Spec splitter, conflict-aware kanban scheduler and two-stage verifier"
  homepage "https://github.com/ffqa/xkb"
  version "0.1.11"
  license "MIT"

  on_macos do
    if Hardware::CPU.arm?
      url "https://github.com/ffqa/xkb/releases/download/v0.1.11/xkb-v0.1.11-darwin-arm64.tar.gz"
      sha256 "a4199c870154ebf7f26c9b8582e63e9179986b9e5e19c869aef6a9ffa942e33f"
    else
      url "https://github.com/ffqa/xkb/releases/download/v0.1.11/xkb-v0.1.11-darwin-amd64.tar.gz"
      sha256 "4898b49cb057a81c23f22d968925fc5d9fd7b56edf74a3a94d1f41bba66623e2"
    end
  end

  on_linux do
    if Hardware::CPU.arm?
      url "https://github.com/ffqa/xkb/releases/download/v0.1.11/xkb-v0.1.11-linux-arm64.tar.gz"
      sha256 "c641bb50e0bdd03766baf52e099d3aa7a4fd24c5834eb284406f0f5c1ae7247d"
    else
      url "https://github.com/ffqa/xkb/releases/download/v0.1.11/xkb-v0.1.11-linux-amd64.tar.gz"
      sha256 "588d80ab83b9c64f9a8828d253d58ed9223c7208576899f969117f8d127e7708"
    end
  end

  def install
    bin.install "xkb"
  end


  service do
    run [opt_bin/"xkb", "server", "--port", "7790"]
    keep_alive true
    working_dir Dir.home
    environment_variables XKB_SERVICE: "1"
    log_path var/"log/xkb.log"
    error_log_path var/"log/xkb.log"
  end

  def caveats
    <<~EOS
      启动常驻调度与 HTTP/SSE 服务:
        xkb server --port 7790

      终端看板:
        xkb
    EOS
  end

  test do
    assert_match "xkb", shell_output("#{bin}/xkb version")
  end
end
