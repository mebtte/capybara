import json
import os
import re
import shutil
import subprocess
import sys
from pathlib import Path

UPGRADE_LIMIT = 30
LEGACY = "capybara-linux-arm64.tar.gz"


def version(tag):
    # 与更新器的三段 uint64 比较保持一致, 合并仅前导零不同的标签.
    if not isinstance(tag, str) or len(tag) > 255 or not re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+", tag):
        return None
    parts = tuple(map(int, tag.split(".")))
    return parts if max(parts) < 2**64 else None


def upgrade_from(tag, tags):
    target = version(tag)
    if target is None:
        raise ValueError("无效的发布标签")
    previous = {v for t in tags if (v := version(t)) is not None and v < target}
    return ",".join(".".join(map(str, v)) for v in sorted(previous, reverse=True)[:UPGRADE_LIMIT])


def prepare(repo, tag):
    # 先汇总各页正式发布, 按版本号截取, 兼顾跳号和后补发布.
    pages = json.loads(subprocess.check_output([
        "gh", "api", "--paginate", "--slurp", f"repos/{repo}/releases?per_page=100",
    ]))
    tags = (r["tag_name"] for page in pages for r in page if not r["draft"] and not r["prerelease"])
    print("CAPYBARA_UPGRADE_FROM=" + upgrade_from(tag, tags))


def publish(repo, tag):
    # 与构建共用同一份名单, 更新器从发布说明首行读取.
    history = os.environ["CAPYBARA_UPGRADE_FROM"]
    tags = history.split(",") if history else []
    if upgrade_from(tag, tags) != history:
        raise ValueError("无效的升级兼容名单")
    archive = Path("build") / f"capybara-{tag}-linux-arm64.tar.gz"
    assets = [archive]
    # 0.0.1 至 0.0.6 的更新器按旧名查找附件, 在兼容期内上传同一份压缩包.
    if any((0, 0, 1) <= version(t) <= (0, 0, 6) for t in tags):
        legacy = archive.with_name(LEGACY)
        shutil.copyfile(archive, legacy)
        assets.append(legacy)
    subprocess.run([
        "gh", "release", "create", tag, *assets, "--repo", repo,
        "--verify-tag", "--title", tag, "--notes", f"<!-- capybara-upgrade-from:{history} -->", "--generate-notes",
    ], check=True)


if __name__ == "__main__":
    repo, tag = os.environ["GITHUB_REPOSITORY"], os.environ["GITHUB_REF_NAME"]
    if sys.argv[1:] == ["prepare"]:
        prepare(repo, tag)
    elif len(sys.argv) == 1:
        publish(repo, tag)
    else:
        raise SystemExit("usage: release.py [prepare]")
