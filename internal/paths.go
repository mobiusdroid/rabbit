package internal

import (
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"runtime"
)

const dbFileName = "expenses.db"

// defaultDBPath returns where the database is kept unless the user chooses another
// file. The error is non-nil if the user's home directory is unknown.
func defaultDBPath() (string, error) {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		dir, err := os.UserConfigDir()
		return filepath.Join(dir, "rabbit", dbFileName), err
	}

	// os.UserConfigDir would be ~/.config here, which people often publish as dotfiles.
	dir := os.Getenv("XDG_DATA_HOME")
	// The XDG specification says to ignore relative paths.
	if !filepath.IsAbs(dir) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(dir, "rabbit", dbFileName), nil
}

// locateDB returns the absolute path of the database to open and logs whether it
// already exists. That is path, or the default location if path is empty, whose
// directory is created if missing. The error is non-nil if the location cannot be
// determined, created or read.
func locateDB(path string) (string, error) {
	useDefault := path == ""
	if useDefault {
		var err error
		if path, err = defaultDBPath(); err != nil {
			return "", err
		}
		// Spending is private, so other users of the computer get no access.
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return "", err
		}
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}

	if _, err := os.Stat(path); err == nil {
		log.Printf("Using the database %s", path)
		return path, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	log.Printf("No database found, so creating a new, empty one: %s", path)

	// Version 0.1.0 kept the database in the current directory. It is not moved
	// automatically because it could be a test copy.
	if old, err := filepath.Abs(dbFileName); useDefault && err == nil {
		if _, err := os.Stat(old); err == nil {
			log.Printf("There is also a database in the current directory: %s", old)
			log.Printf("To use its data, stop the app and copy that file over the new one, or start the app with -db %s", dbFileName)
		}
	}
	return path, nil
}
