class Xkb < Formula
  desc "Spec splitter, conflict-aware kanban scheduler and two-stage verifier"
  homepage "https://github.com/ffqa/xkb"
  version "0.1.10"
  license "MIT"

  on_macos do
    if Hardware::CPU.arm?
      url "https://github.com/ffqa/xkb/releases/download/v0.1.10/xkb-v0.1.10-darwin-arm64.tar.gz"
      sha256 "995ee165f36ec50bba70b29eb21483ad2b08714b935f27846f6497c75ea01933"
    else
      url "https://github.com/ffqa/xkb/releases/download/v0.1.10/xkb-v0.1.10-darwin-amd64.tar.gz"
      sha256 "29a2dee75818ee571e089f222cb4dccdd90b3fb87441a67cc563c8ad00f3b396"
    end
  end

  on_linux do
    if Hardware::CPU.arm?
      url "https://github.com/ffqa/xkb/releases/download/v0.1.10/xkb-v0.1.10-linux-arm64.tar.gz"
      sha256 "62e0223893cd5d775a2109725b7b1e1cc373c4ce4a8ea9a8bf1d9f5b7209cc9a"
    else
      url "https://github.com/ffqa/xkb/releases/download/v0.1.10/xkb-v0.1.10-linux-amd64.tar.gz"
      sha256 "e066627b1dc3ceee6a2eb6e98d41dbde81a92f3c230f89846b1d200171b29e00"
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
