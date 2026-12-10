package snapshot

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"stateproof/internal/sandbox"
	"stateproof/internal/storage"
)

const (
	maxSeedBytes = 32 << 20
	maxDumpBytes = 64 << 20
)

func Create(ctx context.Context, seed, out string) (err error) {
	input, err := openBounded(seed, maxSeedBytes)
	if err != nil {
		return fmt.Errorf("open seed: %w", err)
	}
	defer input.Close()
	lane, err := sandbox.New("", 8080)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, lane.Close()) }()
	if err := lane.PrepareDatabase(ctx); err != nil {
		return err
	}
	sql := io.MultiReader(strings.NewReader("BEGIN;\nSET LOCAL ROLE stateproof_app;\n"), input, strings.NewReader("\nCOMMIT;\n"))
	if err := lane.SQL(ctx, sql, nil, "load synthetic SQL seed"); err != nil {
		return err
	}
	return storage.WriteFile(out, func(file *os.File) error {
		limited := &limitedWriter{writer: file, remaining: maxDumpBytes}
		return lane.Postgres(ctx, nil, limited, "create PostgreSQL archive",
			"pg_dump", "-Fc", "-w", "--no-owner", "--no-acl", "-U", "postgres", "-d", "stateproof")
	})
}

func Open(path string) ([]byte, string, error) {
	file, err := openBounded(path, maxDumpBytes)
	if err != nil {
		return nil, "", err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxDumpBytes+1))
	if err != nil {
		return nil, "", err
	}
	if len(data) > maxDumpBytes {
		return nil, "", errors.New("snapshot exceeds 64 MiB")
	}
	hash := sha256.Sum256(data)
	return data, hex.EncodeToString(hash[:]), nil
}

func Restore(ctx context.Context, lane *sandbox.Lane, archive io.Reader) error {
	return lane.Postgres(ctx, archive, nil, "restore PostgreSQL archive",
		"pg_restore", "-w", "--no-owner", "--no-privileges", "--single-transaction",
		"--role=stateproof_app", "-U", "postgres", "-d", "stateproof")
}

func openBounded(path string, limit int64) (*os.File, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > limit {
		return nil, fmt.Errorf("%s must be a nonempty regular file of at most %d MiB", path, limit>>20)
	}
	return os.Open(path)
}

type limitedWriter struct {
	writer    io.Writer
	remaining int
}

func (limit *limitedWriter) Write(data []byte) (int, error) {
	if len(data) > limit.remaining {
		return 0, errors.New("archive exceeds 64 MiB")
	}
	n, err := limit.writer.Write(data)
	limit.remaining -= n
	return n, err
}
