//go:build !windows

package phonelink

import (
	"errors"
	"os"
	"path/filepath"

	"sshtunnel/internal/config"
)

// filesSupport — вложения принимает только Windows: на Linux не узнать, какой
// рабочий стол показывает RDP (у xrdp он обычно отдельный).
const filesSupport = 0

var (
	inService    = func() bool { return false }
	listSessions = func() ([]winSession, error) { return nil, errors.New("только Windows") }
	selfSession  = func() (uint32, error) { return 0, errors.New("только Windows") }
)

func userRoot() (string, error) {
	dir, err := os.UserCacheDir()
	return filepath.Join(dir, config.DirName(), "attach"), err
}

func putFiles([]string, func() error) error {
	return &fileErr{Code: "unsupported", Text: "вложения принимает только компьютер с Windows"}
}

func putPhoto(data []byte, allow func() error) error {
	if err := allow(); err != nil {
		return err
	}
	return pasteImage(data)
}
