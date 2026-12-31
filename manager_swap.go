package main

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
)

// The helper runs outside target. A failed launch has already stopped the child.
// All moves stay on one volume and refuse to replace an existing destination.
func swapManager(target, next, previous string, launch func(path string, rollback bool) error) error {
	old, err := inspectManagerBinary(target)
	if err != nil {
		return fmt.Errorf("无法确认原管理器，未替换：%w", err)
	}
	restart := func(cause error) error {
		if err := old.check(target); err != nil {
			return fmt.Errorf("%w；无法确认原管理器，未启动：%w", cause, err)
		}
		if err := launch(target, true); err != nil {
			return fmt.Errorf("%w；原管理器已在原位，但重新启动失败：%w", cause, err)
		}
		return fmt.Errorf("%w；已重新启动原管理器", cause)
	}
	staged, err := inspectManagerBinary(next)
	if err != nil {
		return restart(fmt.Errorf("无法读取新版管理器：%w", err))
	}
	if err := old.move(target, previous); err != nil {
		return restart(fmt.Errorf("备份原管理器失败：%w", err))
	}

	err = staged.move(next, target)
	installed := err == nil
	if installed {
		if err = launch(target, false); err == nil {
			return nil // The caller can now clean up previous with the helper.
		}
		err = fmt.Errorf("启动新版管理器失败：%w", err)
	} else {
		err = fmt.Errorf("安装新版管理器失败：%w", err)
	}

	// Never remove a replacement made by another process while waiting for readiness.
	restoreErr := old.check(previous)
	if restoreErr == nil && installed {
		restoreErr = staged.check(target)
		if errors.Is(restoreErr, os.ErrNotExist) {
			restoreErr = nil // The failed executable has already disappeared.
		} else if restoreErr == nil {
			restoreErr = staged.move(target, next)
		}
	}
	if restoreErr == nil {
		restoreErr = old.move(previous, target)
	}
	if restoreErr != nil {
		return fmt.Errorf("%w；恢复原管理器失败：%w。请检查备份：%s", err, restoreErr, previous)
	}
	return restart(err)
}

// File identity alone cannot detect an in-place edit during launch.
type managerBinary struct {
	info os.FileInfo
	sum  [sha256.Size]byte
}

func inspectManagerBinary(path string) (b managerBinary, err error) {
	err = retryManagerFile(func() error {
		b, err = readManagerBinary(path)
		return err
	})
	return b, err
}

func readManagerBinary(path string) (managerBinary, error) {
	var b managerBinary
	info, err := os.Lstat(path)
	if err != nil {
		return b, err
	}
	if !info.Mode().IsRegular() {
		return b, fmt.Errorf("管理器不是普通文件：%s", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return b, err
	}
	defer f.Close()
	// On Windows a path-based FileInfo may look up the file ID after the rename.
	b.info, err = f.Stat()
	if err != nil {
		return b, err
	}
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return b, err
	}
	h.Sum(b.sum[:0])
	return b, nil
}

func (b managerBinary) check(path string) error {
	return retryManagerFile(func() error { return b.checkOnce(path) })
}

func (b managerBinary) checkOnce(path string) error {
	current, err := readManagerBinary(path)
	if err != nil {
		return err
	}
	if !os.SameFile(b.info, current.info) || b.info.Mode() != current.info.Mode() || b.sum != current.sum {
		return fmt.Errorf("管理器文件已被其他程序修改：%s", path)
	}
	return nil
}
