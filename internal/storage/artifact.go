package storage

import (
	"errors"
	"os"
	"path/filepath"
)

func WriteFile(path string, write func(*os.File) error) error {
	temp, err := os.CreateTemp(filepath.Dir(path), ".stateproof-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	writeErr := write(temp)
	if err := errors.Join(writeErr, temp.Close()); err != nil {
		return err
	}
	return os.Rename(temp.Name(), path)
}
