import json
import subprocess
import sys
import tempfile
from pathlib import Path

script = Path(__file__).resolve().with_name("release.py")
legacy = "capybara-linux-arm64.tar.gz"


def release(tag, *names):
    return {
        "tag_name": tag, "draft": False, "prerelease": False,
        "assets": [{"name": name, "state": "uploaded"} for name in names],
    }


with tempfile.TemporaryDirectory() as tmp:
    root = Path(tmp)
    (root / "build").mkdir()
    # 隔离 GitHub CLI, 用分页响应模拟历史并记录实际上传参数.
    gh = root / "gh"
    gh.write_text("""#!/bin/sh
case "$1" in
    api)
        test "$*" = "api --paginate --slurp repos/test/capybara/releases?per_page=100" || exit 1
        /bin/cat history
        ;;
    release) printf '%s\\n' "$@" > args ;;
    *) exit 1 ;;
esac
""")
    gh.chmod(0o755)

    def publish(tag):
        env = dict(PATH=tmp, GITHUB_REPOSITORY="test/capybara", GITHUB_REF_NAME=tag)
        return subprocess.run([sys.executable, script], cwd=root, env=env, capture_output=True)

    def check(tag, pages, both):
        archive = f"build/capybara-{tag}-linux-arm64.tar.gz"
        (root / archive).write_bytes(tag.encode())
        (root / "history").write_text(json.dumps(pages))
        result = publish(tag)
        assert result.returncode == 0, result.stderr
        assets = [archive]
        if both:
            assets.append(f"build/{legacy}")
            assert (root / assets[1]).read_bytes() == (root / archive).read_bytes()
        assert (root / "args").read_text().splitlines() == [
            "release", "create", tag, *assets, "--repo", "test/capybara",
            "--verify-tag", "--title", tag, "--generate-notes",
        ]

    # 查询失败时中止发布, 让重试重新判断是否需要旧名附件.
    (root / "build/capybara-1.0.0-linux-arm64.tar.gz").write_bytes(b"test")
    assert publish("1.0.0").returncode != 0 and not (root / "args").exists()

    old = release("1.0.0", legacy)
    bridge = release("1.0.1", legacy, "capybara-1.0.1-linux-arm64.tar.gz")
    check("1.0.0", [[]], True)
    check("1.0.1", [[old, dict(bridge, draft=True), dict(bridge, prerelease=True)]], True)
    check("1.0.2", [[bridge, old]], False)
    check("1.0.3", [[release("1.0.2", "capybara-1.0.2-linux-arm64.tar.gz")], [bridge, old]], False)
