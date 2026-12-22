#!/bin/sh
set -eu

if [ "$#" -ne 1 ] || [ ! -f "$1" ] || [ ! -s "$1" ]; then
    echo '用法: sh deploy/install.sh build/linux-arm64/capybara' >&2
    exit 1
fi

binary=$1
init=$(dirname "$0")/capybara.init
config="$HOME/Library/Application Support/Capybara/OpenWrt"
for path in "$config/id_ed25519" "$config/known_hosts" "$init"; do
    if [ ! -s "$path" ] || [ ! -r "$path" ]; then
        echo "请检查文件 $path" >&2
        exit 1
    fi
done

# 单次 SSH 传输. 服务脚本已嵌入程序, 部署前用摘要识别已有的受管脚本.
size=$(wc -c < "$binary" | tr -d '[:space:]')
sh -n "$init"
digest=$(shasum -a 256 "$init" | cut -d ' ' -f 1)
remote=$(cat <<'SH'
set -eu
app=/opt/capybara
entry=/usr/bin/capybara
service=/etc/init.d/capybara
uid=$(id -u)

conflict() {
    echo "请核对开发虚拟机的安装路径 $1" >&2
    exit 1
}

# 上传程序在原位执行前, 核对临时目录的属主以及组和其他用户的写权限.
trusted_directory() {
    set -- $(ls -ldn "$1")
    [ "$3" = "$uid" ] || return 1
    [ "$(echo "$1" | cut -c 1,6,9)" = "d--" ]
}

# 旧版使用普通文件, 新版只接受指向指定实际文件的绝对链接.
destination() {
    if [ -L "$1" ]; then
        [ "$(readlink "$1")" = "$2" ] || conflict "$1"
    elif [ -e "$1" ]; then
        [ -f "$1" ] && [ ! -e "$2" ] && [ ! -L "$2" ] || conflict "$1"
        echo "$1"
        return
    fi
    [ ! -L "$2" ] && { [ ! -e "$2" ] || [ -f "$2" ]; } || conflict "$2"
    echo "$2"
}

inspect() {
    for dir in /usr/bin /etc/init.d /opt "$app" "$app/init.d"; do
        [ ! -L "$dir" ] && { [ ! -e "$dir" ] || trusted_directory "$dir"; } || conflict "$dir"
    done
    target=$(destination "$entry" "$app/capybara")
    init=$(destination "$service" "$app/init.d/capybara")
    if [ -f "$init" ]; then
        script_sum=$(sha256sum "$init" | cut -d ' ' -f 1)
        # 与安装器的 legacyScriptDigests 共用相同的脚本识别范围.
        [ "$script_sum" = "$digest" ] ||
            [ "$script_sum" = 2fb77b4b9754e4423dc186c6719bfba97eb9bc2f146745fe9047b32659946a4c ] ||
            [ "$script_sum" = 0b8b242ce829ba1aceaef9f1386065fc032b660b2cfa49d3c40b5f595d0a8e95 ] ||
            conflict "$init"
    elif [ -f "$target" ]; then
        # 卸载后仍有固定程序和数据入口. 孤立的同名文件由管理员核对.
        [ -L "$entry" ] && [ "$(readlink /etc/capybara)" = "$app/data" ] || conflict "$target"
    fi
    current=$target
    if [ -f "$target" ]; then current="$(ls -idn "$target") $(sha256sum "$target")"; fi
}

inspect
previous=$current
dir=/usr/bin
if [ -f "$target" ]; then dir=$(dirname "$target"); fi
program=$(mktemp "$dir/.capybara.XXXXXX")
cleanup() {
    if [ -f "$program" ]; then ucode -e 'require("fs").unlink(ARGV[0])' "$program"; fi
}
trap cleanup EXIT
cat > "$program"
[ "$(wc -c < "$program")" -eq "$size" ] || exit 1
chmod 755 "$program"
"$program" version >/dev/null
inspect
[ "$current" = "$previous" ] || conflict "$entry"

# 首装和旧版迁移由同一命令处理. 开发版更新时原子替换实际程序, 保留入口链接.
if [ -f "$target" ]; then
    mv -f "$program" "$target"
    "$target" install
    # 旧版迁移时 install 已经停止原进程. 新版更新后让 procd 重新加载程序.
    if [ "$target" = "$app/capybara" ]; then
        "$service" restart
        sleep 2
        "$service" running || { echo '请用 logread -e capybara 查看启动日志.' >&2; exit 1; }
    fi
else
    "$program" install
fi
echo 'Capybara 已在 OpenWrt 虚拟机中运行.'
SH
)

# 固定到 UTM 的回环端口, 仅信任该虚拟机的主机密钥.
ssh -T -F /dev/null -p 2222 -i "$config/id_ed25519" \
    -o IdentitiesOnly=yes -o IdentityAgent=none -o BatchMode=yes \
    -o "UserKnownHostsFile=\"$config/known_hosts\"" -o GlobalKnownHostsFile=/dev/null \
    -o StrictHostKeyChecking=yes -o ConnectTimeout=5 root@127.0.0.1 \
    "size=$size
digest=$digest
$remote" < "$binary"
