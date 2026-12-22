#!/bin/sh
set -eu
cd "$(dirname "$0")"
sh -n install.sh
sh -n capybara.init
python3 release_test.py

# 用替身函数验证 procd 注册的参数.
procd_open_instance() { echo open; }
procd_set_param() { echo "$*"; }
procd_close_instance() { echo close; }
. ./capybara.init
test "$USE_PROCD" = 1
test "$START" = 95
test "$STOP" = 10
# 仅模拟系统关机, 校验先记录再停止, 以及记录出错时的停止动作.
test_shutdown() {
    status=$1
    mock_program() { echo "$*"; return "$status"; }
    logger() { echo log; }
    stop() { echo stop; }
    eval "$(sed 's|/usr/bin/capybara record-shutdown|mock_program record-shutdown|' ./capybara.init)"
    shutdown
}
test "$(test_shutdown 0)" = 'record-shutdown
stop'
test "$(test_shutdown 1)" = 'record-shutdown
log
stop'
test "$(start_service)" = 'open
command /usr/bin/capybara
user root
group root
respawn 3600 5 5
term_timeout 190
stdout 1
stderr 1
close'

# 在临时目录模拟 SSH 和 OpenWrt 文件系统.
python3 - <<'PY'
import os
import re
import subprocess
import tempfile
from pathlib import Path

with tempfile.TemporaryDirectory(dir=".") as tmp:
    root = Path(tmp).resolve()
    config = root / "Library/Application Support/Capybara/OpenWrt"
    config.mkdir(parents=True)
    for name in ("id_ed25519", "known_hosts"):
        (config / name).write_text("fixture")
    binary = root / "app"
    binary.write_bytes(b"test\x00\xff\n")
    ssh = root / "ssh"
    ssh.write_text("""#!/bin/sh
printf '%s\\0' "$@" > "$HOME/args"
cat > "$HOME/stdin"
""")
    ssh.chmod(0o755)
    env = dict(os.environ, HOME=str(root), PATH=f"{root}:{os.environ['PATH']}")

    # 用脚本记录 Make 命令, 核对前后端构建收到的版本标签和压缩包名.
    recorder = root / "record-version"
    recorder.write_text('#!/bin/sh\necho "<${VITE_CAPYBARA_VERSION-missing}> $2"\n')
    recorder.chmod(0o755)
    for goals, version in [(["build"], "1.2.3"), (["deploy-dev"], ""), (["build", "deploy-dev"], "")]:
        result = subprocess.run(["make", "-s", f"SHELL={recorder}", "VITE_CAPYBARA_VERSION=1.2.3", *goals],
                                cwd="..", env=env, capture_output=True, text=True, check=True)
        archive = "capybara-1.2.3-linux-arm64.tar.gz" if version else "capybara-linux-arm64.tar.gz"
        assert ("--mode utm" in result.stdout) == ("deploy-dev" in goals)
        for command in ("npm --prefix web run build", "go build", f"build/{archive}"):
            assert any(line.startswith(f"<{version}> ") and command in line for line in result.stdout.splitlines())

    install = ["sh", "install.sh", str(binary)]
    assert subprocess.run(install + ["other"], env=env, capture_output=True).returncode
    subprocess.run(install, env=env, check=True)
    args = (root / "args").read_text().rstrip("\0").split("\0")
    assert args[-2] == "root@127.0.0.1" and args[args.index("-p")+1] == "2222"
    assert args[args.index("-i")+1] == str(config / "id_ed25519")
    assert {"StrictHostKeyChecking=yes", "IdentitiesOnly=yes", "BatchMode=yes",
            f'UserKnownHostsFile="{config}/known_hosts"'} <= set(args)
    assert (root / "stdin").read_bytes() == binary.read_bytes()

    # 在临时根目录运行远端脚本. 用替身程序记录版本探测和安装, 隔离 procd.
    binary.write_text("""#!/bin/sh
echo "$1" >> "$HOME/log"
test "$1" != "$fail"
""")
    subprocess.run(install, env=env, check=True)
    remote = (root / "args").read_text().rstrip("\0").split("\0")[-1]
    remote = re.sub(r"/(?:usr/bin|etc/init.d|etc/capybara|opt)\b", lambda m: str(root) + m.group(), remote)
    remote = remote.replace("sleep 2", ":").replace('"$service" restart', "mock_service restart")
    remote = remote.replace('"$service" running', "mock_service running")
    mock = """mock_service() { echo "$1" >> log; test "$1" != "$fail"; }
ucode() { python3 -c 'from pathlib import Path; import sys; Path(sys.argv[1]).unlink()' "$3"; }
"""
    cmd = ["sh", "-c", mock + remote]
    def run(data=binary.read_bytes(), fail=""):
        return subprocess.run(cmd, input=data, cwd=root, env=dict(env, fail=fail), capture_output=True).returncode
    def events():
        return (root / "log").read_text().splitlines()

    for directory in ("usr/bin", "etc/init.d", "opt/capybara/init.d"):
        (root / directory).mkdir(parents=True)
    program = root / "usr/bin/capybara"
    service = root / "etc/init.d/capybara"
    assert run() == 0 and events() == ["version", "install"]
    assert not list(program.parent.iterdir())

    # 旧版入口是普通文件. 传输或探测失败时保留原程序, 启动和迁移交给 install.
    program.write_bytes(b"old")
    assert run() and program.read_bytes() == b"old"
    service.write_bytes(Path("capybara.init").read_bytes())
    assert run(b"short") and program.read_bytes() == b"old"
    assert run(fail="version") and program.read_bytes() == b"old"
    assert run() == 0 and events()[-2:] == ["version", "install"]
    assert program.read_bytes() == binary.read_bytes()
    first = Path("capybara.init").read_text().replace("读取已保存的运行端口", "监听 8080")
    service.write_text(first)
    assert run() == 0 and service.read_text() == first
    compact = "".join(line for line in first.splitlines(keepends=True) if not line.lstrip().startswith("# "))
    assert len(compact.encode()) == 477
    service.write_text(compact.replace("/usr/bin/capybara", "/usr/bin/replaced", 1))
    program.write_bytes(b"old")
    assert run() and program.read_bytes() == b"old"
    service.write_text(compact)
    assert run() == 0 and service.read_text() == compact

    # 模拟迁移后的目录. 开发部署只替换实际程序, 两个入口保留原链接.
    target = program.rename(root / "opt/capybara/capybara")
    init = service.rename(root / "opt/capybara/init.d/capybara")
    program.symlink_to(target)
    service.symlink_to(init)
    links = [program.lstat(), service.lstat()]
    target.write_bytes(b"old")
    assert run() == 0 and events()[-4:] == ["version", "install", "restart", "running"]
    assert target.read_bytes() == binary.read_bytes()
    assert all(os.path.samestat(old, path.lstat()) for old, path in zip(links, (program, service)))
    for action in ("install", "restart", "running"):
        assert run(fail=action)
    init.write_bytes(b"custom")
    target.write_bytes(b"old")
    assert run() and target.read_bytes() == b"old"
    init.write_bytes(Path("capybara.init").read_bytes())
    target.parent.chmod(0o777)
    assert run() and target.read_bytes() == b"old"
    target.parent.chmod(0o755)
    for path in (program, service, target, init, target.parent, target.parent.parent):
        saved = path.rename(path.with_name(path.name + ".saved"))
        path.symlink_to(saved)
        assert run() and path.is_symlink()
        path.unlink()
        saved.rename(path)
        assert target.read_bytes() == b"old"
PY
echo '部署脚本测试通过.'
