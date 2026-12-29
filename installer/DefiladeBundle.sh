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
state=.DefiladeBundle
history=$state/versions.txt
dll=libgodotsteam.windows.template_release.x86_64.dll
backup=libgodotsteam.beforedfl.dll
loader=55f0291cb5db3acdf8f57b837bf2332f3e26af5407cf5812d0fa62bdabd56ee7
original=6535af56d325af0fff52dbb5de3703d110bb430fdef4e3026d7ece617270e530
pattern='^v[0-9]+\.[0-9]+\.[0-9]+$'
version=$(<"$src/version.txt")
[[ $version =~ $pattern ]] || die '整合包版本无效，请重新解压。'
printf 'Defilade 整合包 %s\n游戏目录：%s\n' "$version" "$PWD"
if [[ -z $action ]]; then
    printf '%s\n' '[1] 安装或更新整合包' '[2] 卸载整合包的 MOD，保留 DFL 和配置' '[3] 完全卸载并恢复原版游戏' '[4] 打开战报分析工具' '[0] 退出，不改动任何文件。'
    read -rp '请输入数字并按回车: ' choice
    case $choice in 1) action=install;; 2) action=uninstall;; 3) action=restore;; 4) action=reports;; 0) exit 0;; *) exit 1;; esac
fi
page=BattleReports.html
if [[ $action == reports ]]; then
    [[ -f $page ]] || die '未找到战报页面，请先选择 1 安装或更新整合包。'
    if command -v xdg-open >/dev/null; then exec xdg-open "$PWD/$page"; fi
    if command -v gio >/dev/null; then exec gio open "$PWD/$page"; fi
    die "请用浏览器打开 $PWD/$page"
fi
if command -v pgrep >/dev/null && pgrep -xi Defilade.exe >/dev/null; then die '请先关闭游戏。'; fi
[[ $src/ != "$(pwd -P)/"* ]] || die '请在游戏目录外解压。'
digest() { local sum; sum=$(sha256sum < "$1") || return 1; printf '%s' "${sum%% *}"; }
check_dir() { [[ ! -L $1 ]] || die "不能操作链接目录：$1"; }
read_mods() {
    mapfile -t ids < "$1/mods.txt"
    ((${#ids[@]})) || die '整合包插件清单为空。'
    local mod
    for mod in "${ids[@]}"; do [[ $mod =~ ^[a-zA-Z0-9_-]+$ ]] || die '插件清单无效。'; done
}
for path in "$state" dfl dfl/plugins "$dll" "$backup"; do check_dir "$path"; done
check_dir "$page"
[[ ! -d $page ]] || die '战报路径被文件夹占用，未修改游戏。'
report_origin=''
restore_report() {
    [[ -n $report_origin && -f $state/report-installed.txt ]] || return 0
    local installed
    installed=$(<"$state/report-installed.txt")
    [[ ! -e $page || $(digest "$page") == "${installed,,}" ]] || die '战报页面已被修改，请先移走 BattleReports.html，再卸载。'
    if [[ -f $report_origin/$page ]]; then cp "$report_origin/$page" "$page"; else rm -f -- "$page"; fi
    rm -- "$state/report-installed.txt"
}
versions=()
declare -A first_mod=()
if [[ -e $state ]]; then
    [[ -f $history ]] || die '发现旧版或不完整的 .DefiladeBundle。请先将它移到游戏目录外妥善保存。'
    mapfile -t versions < "$history"
    ((${#versions[@]})) || die '备份记录无效，已停止。'
    for v in "${versions[@]}"; do
        [[ $v =~ $pattern ]] || die '备份记录无效，已停止。'
        dir=$state/$v
        check_dir "$dir"
        if [[ -z $report_origin && -f $dir/report.txt ]]; then
            report_origin=$dir
            prior=$(<"$dir/report.txt")
            [[ $prior == - || $(digest "$dir/$page") == "${prior,,}" ]] || die '战报页面备份校验失败，已停止。'
        fi
        if [[ $action != uninstall ]]; then
            saved_hash=$(digest "$dir/$dll")
            [[ $saved_hash == "$original" || $saved_hash == "$loader" ]] || die "备份 DLL 校验失败：$v"
        fi
        read_mods "$dir"
        for id in "${ids[@]}"; do first_mod[$id]=${first_mod[$id]:-$dir}; done
        mapfile -t existing < "$dir/existing.txt"
        for id in "${existing[@]}"; do
            [[ $id =~ ^[a-zA-Z0-9_-]+$ && -d $dir/plugins/$id ]] || die '插件备份不完整，已停止。'
        done
    done
fi
if [[ $action == uninstall || $action == restore ]]; then
    ((${#versions[@]})) || die '没有找到本工具的备份，未改动游戏。手动安装的旧版请按 INSTALL.md 卸载。'
    for id in "${!first_mod[@]}"; do check_dir "dfl/plugins/$id"; done
    if [[ $action == uninstall ]]; then
        restore_report
        for id in "${!first_mod[@]}"; do rm -rf -- "dfl/plugins/$id"; done
        echo '整合包 MOD 已移除。已保留 DFL、配置和备份。以后可以选 1 重装，或选 3 恢复原版。'
        exit 0
    fi
    source_dll=$state/${versions[0]}/$dll
    fresh=true
    if [[ $(digest "$source_dll") != "$original" ]]; then fresh=false; source_dll=$backup; fi
    [[ -f $source_dll && $(digest "$source_dll") == "$original" ]] || die '找不到有效的原版 DLL 备份。未修改游戏，可选 2 仅卸载 MOD。'
    [[ $(digest "$dll") == "$loader" ]] || die '游戏 DLL 已更改，无法安全还原。备份已保留。'
    [[ ! -e $backup || $(digest "$backup") == "$original" ]] || die '游戏目录的原版 DLL 备份已更改，已停止。'
    for plugin in dfl/plugins/*/; do
        id=$(basename "$plugin")
        [[ -n ${first_mod[$id]:-} ]] || die "发现其他插件 $id。为避免使它失效，已停止。请选择 2 保留 DFL。"
    done
    restore_report
    for id in "${!first_mod[@]}"; do
        target=dfl/plugins/$id
        saved=${first_mod[$id]}/plugins/$id
        rm -rf -- "$target"
        if [[ -d $saved ]]; then mkdir -p dfl/plugins; cp -a "$saved" "$target"; fi
    done
    for v in "${versions[@]}"; do
        mapfile -t added < "$state/$v/added.txt"
        for line in "${added[@]}"; do
            [[ $line =~ ^([a-fA-F0-9]{64})\ ([a-zA-Z0-9_.-]+)$ ]] || die '新增文件记录无效。'
            path=dfl/${BASH_REMATCH[2]}
            if [[ -f $path && $(digest "$path") == "${BASH_REMATCH[1],,}" ]]; then rm -- "$path"; fi
        done
    done
    if $fresh; then
        for path in dfl/plugins dfl; do
            remaining=("$path"/*)
            if [[ -d $path && ${#remaining[@]} == 0 ]]; then rmdir "$path"; fi
        done
    fi
    cp "$source_dll" "$dll"
    [[ $(digest "$dll") == "$original" ]] || die '还原失败，备份已保留。'
    rm -f -- "$backup"
    for v in "${versions[@]}"; do rm -rf -- "$state/$v"; done
    rm -- "$history"
    remaining=("$state"/*)
    if ((${#remaining[@]} == 0)); then rmdir "$state"; fi
    echo '已恢复原版 DLL，游戏不再加载 MOD。安装前已有的插件文件和改过的配置已保留。'
    exit 0
fi
[[ $action == install ]] || die '请选择 install、uninstall、restore 或 reports。'
read_mods "$src"
if [[ " ${ids[*]} " == *' battle_reports '* && ! -f $src/$page ]]; then die '缺少 BattleReports.html，请完整解压整合包。'; fi
for id in "${ids[@]}"; do
    check_dir "dfl/plugins/$id"
    [[ -f $src/dfl/plugins/$id/plugin.json && -f $src/dfl/plugins/$id/main.gd ]] || die "插件不完整：$id"
done
[[ $(digest "$src/$dll") == "$loader" ]] || die '整合包 DLL 校验失败。'
fresh=false
current=$(digest "$dll")
if [[ $current == "$original" ]]; then
    fresh=true
    [[ ${#versions[@]} == 0 && ! -e $backup && ! -e dfl/core.gd && ! -e dfl/plugins ]] || die '发现旧版加载器或备份，未覆盖原文件。'
else
    [[ $current == "$loader" && -f dfl/core.gd ]] || die '无法确认已有 DFL 版本，请按说明手动安装。'
fi
dir=$state/$version
if ((${#versions[@]})) && [[ $(printf '%s\n' "${versions[-1]}" "$version" | sort -V | tail -1) != "$version" ]]; then die '请使用最新整合包，不支持直接降级。'; fi
if ((${#versions[@]} == 0)) || [[ ${versions[-1]} != "$version" ]]; then
    [[ ! -e $dir ]] || die "发现未完成的备份：$dir"
    mkdir -p "$dir"
    cp "$dll" "$src/mods.txt" "$dir/"
    : > "$dir/existing.txt"
    for id in "${ids[@]}"; do
        if [[ -d dfl/plugins/$id ]]; then
            mkdir -p "$dir/plugins"
            cp -a "dfl/plugins/$id" "$dir/plugins/"
            printf '%s\n' "$id" >> "$dir/existing.txt"
        fi
    done
    : > "$dir/added.txt"
    for path in "$src"/dfl/*; do
        file=${path##*/}
        if [[ -f $path && ! -e dfl/$file && ( $fresh == true || $file == dynamic_teams.json ) ]]; then
            sum=$(digest "$path")
            printf '%s %s\n' "$sum" "$file" >> "$dir/added.txt"
        fi
    done
    if [[ -f $src/$page ]]; then
        prior=-
        if [[ -f $page ]]; then
            cp "$page" "$dir/"
            prior=$(digest "$dir/$page")
        fi
        printf '%s' "$prior" > "$dir/report.txt"
    fi
    printf '%s\n' "$version" >> "$history"
else
    cmp -s "$dir/mods.txt" "$src/mods.txt" || die '同一版本的插件清单不一致，已停止。'
fi
mkdir -p dfl/plugins
mapfile -t added < "$dir/added.txt"
for line in "${added[@]}"; do
    [[ $line =~ ^([a-fA-F0-9]{64})\ ([a-zA-Z0-9_.-]+)$ ]] || die '新增文件记录无效。'
    file=${BASH_REMATCH[2]}
    if [[ ! -e dfl/$file ]]; then cp "$src/dfl/$file" dfl/; fi
done
for id in "${ids[@]}"; do
    rm -rf -- "dfl/plugins/$id"
    cp -R "$src/dfl/plugins/$id" dfl/plugins/
done
if $fresh; then cp "$dll" "$backup"; cp "$src/$dll" "$dll"; fi
if [[ -f $src/$page ]]; then
    cp "$src/$page" "$page"
    digest "$page" > "$state/report-installed.txt"
fi
echo "安装完成。卸载时需要此备份，请勿删除：$PWD/$dir"
