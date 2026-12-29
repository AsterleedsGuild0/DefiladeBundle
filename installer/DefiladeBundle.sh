#!/usr/bin/env bash
set -euo pipefail
shopt -s nullglob dotglob
src=$(cd -- "$(dirname -- "$0")" && pwd -P)
action=${1:-}
game=${2:-}
die() { echo "$1" >&2; exit 1; }
if [[ -z $action ]]; then
    read -rp '1 安装或更新，2 卸载（请先关闭游戏）: ' choice
    case $choice in 1) action=install;; 2) action=uninstall;; *) exit 1;; esac
fi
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
state=.DefiladeBundle
dll=libgodotsteam.windows.template_release.x86_64.dll
backup=libgodotsteam.beforedfl.dll
loader=55f0291cb5db3acdf8f57b837bf2332f3e26af5407cf5812d0fa62bdabd56ee7
original=6535af56d325af0fff52dbb5de3703d110bb430fdef4e3026d7ece617270e530
check() { [[ $(sha256sum < "$1") == "$2 "* ]] || die "DLL 校验失败：$1"; }
save=DefiladeBundle-backup-$(date +%Y%m%d-%H%M%S)-$$
if [[ $action == install ]]; then
    plugins=("$src"/dfl/plugins/*/)
    ((${#plugins[@]})) || die '请完整解压整合包。'
    [[ $src != "$(pwd -P)" ]] || die '请在游戏目录外解压。'
    check "$src/$dll" "$loader"
    if [[ ! -e dfl ]]; then
        [[ ! -e $backup && ! -e $state ]] || die '存在旧备份，已停止。'
        check "$dll" "$original"
        mkdir -p "$state/plugins"
        cp "$dll" "$backup"
        cp -R "$src/dfl" dfl
        cp "$src/$dll" "$state/new.dll"
        mv "$state/new.dll" "$dll"
        mkdir "$state/loader"
        for p in "${plugins[@]}"; do mkdir "$state/plugins/$(basename "$p")"; done
    else
        [[ -f dfl/core.gd ]] || die '未找到 DFL。'
        check "$dll" "$loader"
        mkdir -p "$state/plugins" dfl/plugins
        for p in "${plugins[@]}"; do
            id=$(basename "$p")
            target=dfl/plugins/$id
            record=$state/plugins/$id
            if [[ -e $target ]]; then
                if [[ -d $record ]]; then
                    mkdir -p "$save"
                    mv "$target" "$save/$id"
                else
                    mkdir "$record"
                    mv "$target" "$record/original"
                fi
            fi
            mkdir -p "$record"
            cp -R "$p" "$target"
        done
        for file in "$src"/dfl/*.json; do
            if [[ ! -e dfl/${file##*/} ]]; then cp "$file" dfl/; fi
        done
    fi
    echo "安装完成：$PWD"
elif [[ $action == uninstall ]]; then
    [[ -d $state/plugins ]] || die '未找到脚本安装记录，请按说明手动卸载。'
    if [[ -d $state/loader ]]; then check "$dll" "$loader"; check "$backup" "$original"; fi
    mkdir -p "$save/plugins"
    for record in "$state"/plugins/*; do
        target=dfl/plugins/${record##*/}
        if [[ -e $target ]]; then mv "$target" "$save/plugins/"; fi
        if [[ -d $record/original ]]; then mv "$record/original" "$target"; fi
    done
    remaining=(dfl/plugins/*/)
    if [[ -d $state/loader && ${#remaining[@]} == 0 ]]; then
        cp "$backup" "$state/original.dll"
        mv "$state/original.dll" "$dll"
        mv dfl "$backup" "$save/"
    fi
    mv "$state" "$save/state"
    echo "卸载完成，备份保留在 $PWD/$save"
else
    die '请选择 install 或 uninstall。'
fi
