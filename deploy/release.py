import json
import os
import re
import shutil
import subprocess
from pathlib import Path

LEGACY = "capybara-linux-arm64.tar.gz"


def archive_name(tag):
    return f"capybara-{tag}-linux-arm64.tar.gz"


def published_both(release):
    tag = release["tag_name"]
    if release["draft"] or release["prerelease"] or not re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+", tag):
        return False
    names = {asset["name"] for asset in release["assets"] if asset["state"] == "uploaded"}
    return LEGACY in names and archive_name(tag) in names


def publish(repo, tag):
    # 在全部正式发布中查找过渡版, 后续单包发布也能识别已完成的过渡.
    pages = json.loads(subprocess.check_output([
        "gh", "api", "--paginate", "--slurp", f"repos/{repo}/releases?per_page=100",
    ]))
    archive = Path("build") / archive_name(tag)
    assets = [archive]
    if not any(published_both(release) for page in pages for release in page):
        # 直接复制构建时校验过的压缩包, 保持两个附件的 SHA-256 一致.
        legacy = archive.with_name(LEGACY)
        shutil.copyfile(archive, legacy)
        assets.append(legacy)
    subprocess.run([
        "gh", "release", "create", tag, *assets, "--repo", repo,
        "--verify-tag", "--title", tag, "--generate-notes",
    ], check=True)


if __name__ == "__main__":
    publish(os.environ["GITHUB_REPOSITORY"], os.environ["GITHUB_REF_NAME"])
