#!/usr/bin/env bash
set -euo pipefail
shopt -s nullglob dotglob
src=$(cd -- "$(dirname -- "$0")" && pwd -P)
action=${1:-}
game=${2:-}
die() { echo "$1" >&2; exit 1; }
find_games() {
    local steam lib apps manifest folder candidate
    local -a libraries=()
    for steam in "${XDG_DATA_HOME:-$HOME/.local/share}/Steam" "$HOME/.steam/steam" "$HOME/.steam/root" "$HOME/.var/app/com.valvesoftware.Steam/.local/share/Steam"; do
        [[ -d $steam/steamapps ]] || continue
        libraries+=("$steam")
        if [[ -r $steam/steamapps/libraryfolders.vdf ]]; then
            while IFS= read -r lib; do libraries+=("$lib"); done < <(
                sed -n 's/^[[:space:]]*"path"[[:space:]]*"\([^"]*\)".*/\1/p' "$steam/steamapps/libraryfolders.vdf"
            )
        fi
    done
    for lib in "${libraries[@]}"; do
        apps=$lib/steamapps
        manifest=$apps/appmanifest_5246700.acf
        folder=''
        if [[ -r $manifest ]]; then
            folder=$(sed -n 's/^[[:space:]]*"installdir"[[:space:]]*"\([^"/]*\)".*/\1/p' "$manifest")
        fi
        candidate=$apps/common/${folder:-Defilade}
        if [[ -f $candidate/Defilade.exe ]]; then realpath -- "$candidate"; fi
    done
}
if [[ -z $game ]]; then
    mapfile -t games < <(find_games | sort -u)
    if ((${#games[@]} == 1)); then
        game=${games[0]}
    else
        if ((${#games[@]})); then printf '%s\n' "${games[@]}"; fi
        read -rp '输入 Defilade.exe 所在文件夹: ' game
        [[ -n $game ]] || exit 1
    fi
fi
[[ -f $game/Defilade.exe ]] || die '请选择正确的游戏目录。'
if command -v pgrep >/dev/null && pgrep -xi Defilade.exe >/dev/null; then die '请先关闭游戏。'; fi
cd -- "$game"
echo "Defilade 整合包管理工具 · 游戏目录：$PWD"
if [[ -z $action ]]; then
    printf '%s\n' '[1] 安装或更新整合包' '[2] 卸载整合包的 MOD，保留 DFL 和配置' '[3] 完全卸载并恢复原版游戏' '[0] 退出'
    read -rp '请选择: ' choice
    case $choice in 1) action=install;; 2) action=uninstall;; 3) action=restore;; 0) exit 0;; *) exit 1;; esac
fi
if command -v pgrep >/dev/null && pgrep -xi Defilade.exe >/dev/null; then die '请先关闭游戏。'; fi
[[ $src/ != "$(pwd -P)/"* ]] || die '请在游戏目录外解压。'
dll=libgodotsteam.windows.template_release.x86_64.dll
backup=libgodotsteam.beforedfl.dll
loader=55f0291cb5db3acdf8f57b837bf2332f3e26af5407cf5812d0fa62bdabd56ee7
original=6535af56d325af0fff52dbb5de3703d110bb430fdef4e3026d7ece617270e530
check() { [[ -f $1 && $(sha256sum < "$1") == "$2 "* ]] || die "DLL 校验失败：$1，未执行操作。"; }
mapfile -t ids < "$src/mods.txt"
((${#ids[@]})) || die '整合包插件清单为空。'
for id in "${ids[@]}"; do [[ $id =~ ^[a-zA-Z0-9_-]+$ ]] || die '整合包插件清单无效。'; done
save=DefiladeBundle-backup-$(date +%Y%m%d-%H%M%S)-$$
[[ ! -e $save ]] || die '备份目录已存在。'
case $action in
    restore)
        check "$backup" "$original"
        check "$dll" "$loader"
        others=()
        for dir in dfl/plugins/*/; do
            plugin=$(basename "$dir")
            for id in "${ids[@]}"; do [[ $id != "$plugin" ]] || continue 2; done
            others+=("$plugin")
        done
        if ((${#others[@]})); then
            echo "以下其他插件也将停用并移入备份：${others[*]}"
            read -rp '输入 YES 继续，直接回车取消: ' answer
            [[ $answer == YES ]] || exit 0
        fi
        mkdir "$save"
        cp "$dll" "$save/"
        mv -f "$backup" "$dll"
        if [[ -e dfl ]]; then mv dfl "$save/"; fi
        echo "已恢复原版。备份：$PWD/$save"
        exit 0;;
    install)
        check "$src/$dll" "$loader"
        for id in "${ids[@]}"; do
            [[ -f $src/dfl/plugins/$id/plugin.json && -f $src/dfl/plugins/$id/main.gd ]] || die "插件不完整：$id"
        done
        if [[ ! -e dfl ]]; then
            [[ ! -e $backup ]] || die '存在旧备份，已停止。'
            check "$dll" "$original"
            stage=$(mktemp -d ./DefiladeBundle-install-XXXXXXXX)
            cp -R "$src/dfl" "$stage/dfl"
            cp "$src/$dll" "$stage/$dll"
            cp "$dll" "$stage/$backup"
            mv "$stage/dfl" "$stage/$backup" .
            mv -f "$stage/$dll" "$dll"
            rmdir "$stage"
            echo '安装完成。'
            exit 0
        fi
        [[ -f dfl/core.gd ]] || die '未找到 DFL。'
        check "$dll" "$loader"
        mkdir -p dfl/plugins
        for file in "$src"/dfl/*.json; do
            if [[ ! -e dfl/${file##*/} ]]; then cp "$file" dfl/; fi
        done;;
    uninstall) ;;
    *) die '请选择 install、uninstall 或 restore。';;
esac
for id in "${ids[@]}"; do
    target=dfl/plugins/$id
    if [[ -e $target ]]; then
        mkdir -p "$save/plugins"
        mv "$target" "$save/plugins/"
    fi
    if [[ $action == install ]]; then cp -R "$src/$target" "$target"; fi
done
if [[ $action == install ]]; then echo '安装完成。'; else echo '整合包 MOD 已移除，保留 DFL 和配置。'; fi
if [[ -d $save ]]; then echo "备份：$PWD/$save"; fi
