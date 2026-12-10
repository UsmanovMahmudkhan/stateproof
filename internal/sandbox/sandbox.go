package sandbox

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"stateproof"
	"stateproof/internal/workflow"
)

const RunnerImage = "stateproof-runner:local"

type Lane struct {
	project     string
	dir         string
	environment []string
	appPassword string
}

func New(image string, port int) (*Lane, error) {
	dir, err := os.MkdirTemp("", "stateproof-")
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, "compose.yaml"), stateproof.SandboxCompose, 0o600); err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	project := "stateproof-" + randomHex(12)
	password := randomHex(32)
	environment := []string{
		"STATEPROOF_APP_IMAGE=" + image,
		"STATEPROOF_APP_PORT=" + strconv.Itoa(port),
		"STATEPROOF_ADMIN_PASSWORD=" + randomHex(32),
		"STATEPROOF_APP_PASSWORD=" + password,
	}
	return &Lane{
		project: project, dir: dir, environment: environment, appPassword: password,
	}, nil
}

func randomHex(size int) string {
	buffer := make([]byte, size)
	rand.Read(buffer)
	return hex.EncodeToString(buffer)
}

func ImageID(ctx context.Context, image string) (string, error) {
	cmd := exec.CommandContext(ctx, "docker", "image", "inspect", "--format", "{{.Id}}", "--", image)
	out, err := cmd.Output()
	id := strings.TrimSpace(string(out))
	if err != nil || !workflow.ImageID(id) {
		return "", fmt.Errorf("could not resolve local Docker image %s", image)
	}
	return id, nil
}

func (lane *Lane) PrepareDatabase(ctx context.Context) error {
	err := lane.compose(ctx, nil, nil, "start isolated PostgreSQL", "up", "-d", "--wait", "--wait-timeout", "35", "--no-build", "--no-deps", "db")
	if err != nil {
		return err
	}
	sql := fmt.Sprintf("CREATE ROLE stateproof_app LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION PASSWORD '%s';\nALTER DATABASE stateproof OWNER TO stateproof_app;\n", lane.appPassword)
	return lane.SQL(ctx, strings.NewReader(sql), nil, "initialize isolated database role")
}

func (lane *Lane) StartApp(ctx context.Context) error {
	return lane.compose(ctx, nil, nil, "start isolated application", "up", "-d", "--no-build", "--no-deps", "app")
}

func (lane *Lane) Run(ctx context.Context, input io.Reader) ([]byte, error) {
	var output boundedBuffer
	err := lane.compose(ctx, input, &output, "execute isolated HTTP workflow", "run", "--rm", "--no-deps", "-T", "runner")
	return output.Bytes(), err
}

func (lane *Lane) SQL(ctx context.Context, input io.Reader, output io.Writer, action string) error {
	return lane.Postgres(ctx, input, output, action, "psql", "-X", "-qAt", "-w", "-v", "ON_ERROR_STOP=1", "-U", "postgres", "-d", "stateproof")
}

func (lane *Lane) Postgres(ctx context.Context, input io.Reader, output io.Writer, action string, command ...string) error {
	args := append([]string{"exec", "-T", "db"}, command...)
	return lane.compose(ctx, input, output, action, args...)
}

func (lane *Lane) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	err := lane.compose(ctx, nil, nil, "clean up isolated lane", "down", "--volumes", "--remove-orphans", "--timeout", "5")
	if err != nil {
		err = fmt.Errorf("%w (Docker Compose project %s)", err, lane.project)
	}
	return errors.Join(err, os.RemoveAll(lane.dir))
}

func (lane *Lane) compose(ctx context.Context, input io.Reader, output io.Writer, action string, args ...string) error {
	flags := []string{"compose", "--ansi", "never", "--env-file", os.DevNull, "--project-name", lane.project,
		"--project-directory", lane.dir, "-f", filepath.Join(lane.dir, "compose.yaml")}
	cmd := exec.CommandContext(ctx, "docker", append(flags, args...)...)
	cmd.WaitDelay = 2 * time.Second
	for _, item := range os.Environ() {
		if !strings.HasPrefix(item, "COMPOSE_") && !strings.HasPrefix(item, "STATEPROOF_") {
			cmd.Env = append(cmd.Env, item)
		}
	}
	cmd.Env = append(cmd.Env, lane.environment...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = input, output, io.Discard
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("%s: %w", action, ctx.Err())
		}
		return fmt.Errorf("%s: %w", action, err)
	}
	return nil
}

type boundedBuffer struct {
	bytes.Buffer
}

func (buffer *boundedBuffer) Write(data []byte) (int, error) {
	if buffer.Len()+len(data) > workflow.MaxFileBytes {
		return 0, errors.New("subprocess output exceeds 16 MiB")
	}
	return buffer.Buffer.Write(data)
}
