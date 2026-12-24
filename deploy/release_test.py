import json
import subprocess
import sys
import tempfile
from pathlib import Path

script = Path(__file__).resolve().with_name("release.py")
legacy = "capybara-linux-arm64.tar.gz"


def release(tag, draft=False, prerelease=False):
    return {"tag_name": tag, "draft": draft, "prerelease": prerelease}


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

    def run(tag, *args, **variables):
        env = dict(PATH=tmp, GITHUB_REPOSITORY="test/capybara", GITHUB_REF_NAME=tag, **variables)
        return subprocess.run([sys.executable, script, *args], cwd=root, env=env, capture_output=True, text=True)

    def check(tag, pages, versions, both=False):
        archive = f"build/capybara-{tag}-linux-arm64.tar.gz"
        (root / archive).write_bytes(tag.encode())
        (root / "history").write_text(json.dumps(pages))
        ready = run(tag, "prepare")
        assert ready.returncode == 0, ready.stderr
        expected = ",".join(versions)
        assert ready.stdout == f"CAPYBARA_UPGRADE_FROM={expected}\n", ready.stdout
        # 模拟构建后远端记录变化. 上传的说明和附件选择均以构建时的名单为准.
        (root / "history").write_text("invalid")
        result = run(tag, CAPYBARA_UPGRADE_FROM=expected)
        assert result.returncode == 0, result.stderr
        assets = [archive]
        if both:
            assets.append(f"build/{legacy}")
            assert (root / assets[1]).read_bytes() == (root / archive).read_bytes()
        assert (root / "args").read_text().splitlines() == [
            "release", "create", tag, *assets, "--repo", "test/capybara",
            "--verify-tag", "--title", tag, "--notes", f"<!-- capybara-upgrade-from:{expected} -->", "--generate-notes",
        ]

    # 查询失败, 兼容名单丢失或损坏时中止发布.
    (root / "build/capybara-1.0.0-linux-arm64.tar.gz").write_bytes(b"test")
    assert run("1.0.0", "prepare").returncode != 0
    (root / "history").write_text("[[]]")
    assert run(f"1.0.{2**64}", "prepare").returncode != 0
    assert run("1.0.0").returncode != 0
    for bad in ["1.0.0", "0.1.0,0.2.0", "0.1.0,invalid", ",".join(f"0.0.{i}" for i in range(31, 0, -1))]:
        assert run("1.0.0", CAPYBARA_UPGRADE_FROM=bad).returncode != 0
    assert not (root / "args").exists()

    check("0.0.1", [[]], [])
    check("0.0.2", [[release("0.0.1")]], ["0.0.1"], both=True)
    check("2.0.0", [
        [release("0.0.7"), release("1.9.1"), release("1.10.0"), release("2.0.0"), release("3.0.0")],
        [release("1.11.0", draft=True), release("1.12.0", prerelease=True), release("1.10.0"),
         release("01.009.1"), release("v1.2.0"), release("1.2.0-beta"), release("1.2.0\n"),
         release("1.2." + "0" * 252), release("1.2." + "0" * 250 + "1"),
         release(f"1.2.{2**64}"), release(f"1.2.{2**64 - 1}")],
    ], ["1.10.0", "1.9.1", f"1.2.{2**64 - 1}", "1.2.1", "0.0.7"])

    # 0.0.6 位于第 30 位时仍带旧包, 新增一个正式版后第 31 位自动退出名单.
    previous = [f"0.0.{i}" for i in range(35, 5, -1)]
    pages = [[release("0.0.6"), release("0.0.06")], [release(t) for t in previous[:-1]]]
    check("0.0.36", pages, previous, both=True)
    check("0.1.0", [*pages, [release("0.0.36")]], ["0.0.36", *previous[:-1]])
