package app

import (
	"context"
	"errors"
	"fmt"
	platform "github.com/AsterleedsGuild0/DefiladeBundle/internal/game"
	"github.com/AsterleedsGuild0/DefiladeBundle/internal/storage"
	"github.com/egoist/mygo"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	updateHelper  = "--manager-update"
	updateRestart = "--manager-restart"
	updatePrefix  = ".dfm-update-"
)

// Each handoff uses a private pipe. Keep the writer open until process exit:
// a PID check could mistake a reused PID for the original manager.
var updateLifetime io.WriteCloser

func prepareManagerUpdate(ctx context.Context, archive string, u candidate) (err error) {
	if !u.managerUpdate() {
		return errors.New("没有适用的新版管理器")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp(filepath.Dir(exe), updatePrefix)
	if err != nil {
		return fmt.Errorf("请确认管理器所在目录可写：%w", err)
	}
	defer func() {
		if err != nil {
			os.RemoveAll(dir)
		}
	}()
	next := filepath.Join(dir, "next")
	if err = stageManager(ctx, archive, u.Hash, next); err != nil {
		return err
	}
	hash, err := storage.HashFile(next)
	if err != nil {
		return err
	}
	// Run the current (known working) program from a separate file. In
	// particular, Windows cannot replace the executable of a running process.
	helper := filepath.Join(dir, filepath.Base(exe))
	if err = storage.CopyAtomic(exe, helper); err != nil {
		return err
	}
	if err = os.Chmod(helper, 0700); err != nil {
		return err
	}
	err = startManagerProcess(ctx, helper, version, updateHelper, u.Version, hash)
	return err
}

// The old UI waits for the helper to accept the handoff; the helper waits
// for the replacement window, not merely for successful process creation.
func startManagerProcess(ctx context.Context, path, expected string, args ...string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	cmd := exec.Command(path, args...)
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return err
	}
	defer out.Close()
	if err = cmd.Start(); err != nil {
		return err
	}
	ready := make(chan error, 1)
	go func() {
		b := make([]byte, len(expected)+1)
		if _, e := io.ReadFull(out, b); e != nil || string(b) != expected+"\n" {
			ready <- errors.New("管理器未正常启动或版本不符")
			return
		}
		if _, e := io.WriteString(in, "1"); e != nil {
			ready <- e
			return
		}
		// A successful pipe write alone does not prove the child is running.
		if _, e := io.ReadFull(out, b[:1]); e != nil || b[0] != '1' {
			ready <- errors.New("管理器启动后未确认接管")
			return
		}
		ready <- nil
	}()
	select {
	case err = <-ready:
		if err == nil {
			err = ctx.Err()
		}
	case <-ctx.Done():
		err = ctx.Err()
	case <-time.After(30 * time.Second):
		err = errors.New("管理器启动超时")
	}
	if err != nil {
		cmd.Process.Kill()
		cmd.Wait()
		return err
	}
	updateLifetime = in
	cmd.Process.Release()
	return nil
}

func confirmHandoff() bool {
	st, err := os.Stdin.Stat()
	if err != nil || st.Mode()&os.ModeNamedPipe == 0 {
		return false
	}
	if _, err := fmt.Fprintln(os.Stdout, version); err != nil {
		return false
	}
	var b [1]byte
	if _, err = io.ReadFull(os.Stdin, b[:]); err != nil || b[0] != '1' {
		return false
	}
	_, err = os.Stdout.Write(b[:])
	return err == nil
}

func waitForExit() bool {
	var b [1]byte
	_, err := os.Stdin.Read(b[:])
	return err == io.EOF
}

// Hold the same per-user lock across the gap between the two GUI instances.
// A double-click in that gap must not win MyGo's single-instance lock.
func managerUpdateInProgress() bool {
	unlock, err := platform.LockGame(platform.DataDir)
	if err == nil {
		unlock()
	}
	return managerLockBusy(err)
}

func applyManagerUpdate() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	dir := filepath.Dir(exe)
	name := filepath.Base(dir)
	if len(os.Args) != 4 || !strings.HasPrefix(name, updatePrefix) || !managerUpgrade(version, os.Args[2]) || !storage.ValidHash(os.Args[3]) {
		return errors.New("更新程序参数无效")
	}
	// The helper has the same name as its parent. Never take arbitrary
	// replacement or destination paths from the command line.
	target := filepath.Join(filepath.Dir(dir), filepath.Base(exe))
	next, previous := filepath.Join(dir, "next"), filepath.Join(dir, "previous")
	unlock, err := platform.LockGame(platform.DataDir)
	if err != nil {
		return err
	}
	defer unlock()
	original, err := storage.HashFile(exe)
	if err != nil {
		return err
	}
	old, err := inspectManagerBinary(target)
	if err != nil || fmt.Sprintf("%x", old.sum) != original {
		return errors.New("原管理器已变更，取消更新")
	}
	if !confirmHandoff() || !waitForExit() {
		return errors.New("未收到管理器退出确认")
	}
	launch := func(path string, rollback bool) error {
		expected := os.Args[2]
		if rollback {
			expected = version
		}
		return startManagerProcess(context.Background(), path, expected, updateRestart, expected, name, os.Args[2])
	}
	if err := old.check(target); err != nil {
		return fmt.Errorf("管理器在退出时已变更，取消更新：%w", err)
	}
	if staged, e := inspectManagerBinary(next); e != nil || fmt.Sprintf("%x", staged.sum) != os.Args[3] {
		err = errors.Join(badHash, launch(target, true))
	} else {
		err = swapManager(target, next, previous, launch)
	}
	if err == nil {
		removeUpdateFile(previous)
	} else if h, e := storage.HashFile(next); e == nil && h == os.Args[3] {
		removeUpdateFile(next)
	}
	return err
}

func (a *desktop) managerRestarted() {
	if os.Args[2] != version {
		mygo.App.Quit()
		return
	}
	// Reopen the saved installation without rewriting preferences or starting
	// a legacy migration as a side effect of updating the manager.
	if a.cfg.Game != "" {
		a.selectGame(a.cfg.Game, true)
	}
	if !confirmHandoff() {
		mygo.App.Quit()
		return
	}
	go cleanUpdateHelper(os.Args[3])
	if version != os.Args[4] {
		a.record("更新管理器", "失败", "更新至 "+os.Args[4]+" 失败，已恢复 "+version+"。请查看管理器日志。")
		return
	}
	a.record("更新管理器", "成功", "管理器已更新至 "+version)
	if a.cfg.CheckUpdates && !pendingGame(a.local) {
		a.refresh()
	}
}

// On Windows the pipe can reach EOF before the OS releases the image.
// Only unlink known files and the empty directory, never a recovery backup.
func removeUpdateFile(path string) {
	err := retryManagerFile(func() error { return os.Remove(path) })
	if err != nil && !os.IsNotExist(err) {
		logEvent("提示  更新管理器  未清理临时文件：" + err.Error())
	}
}
func cleanUpdateHelper(name string) {
	exe, err := os.Executable()
	if err != nil || !strings.HasPrefix(name, updatePrefix) || !platform.SafePath(name) || filepath.Base(name) != name || !waitForExit() {
		return
	}
	dir := filepath.Join(filepath.Dir(exe), name)
	removeUpdateFile(filepath.Join(dir, filepath.Base(exe)))
	removeUpdateFile(dir)
}
