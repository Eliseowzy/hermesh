package codex

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	sessionv1 "github.com/hermeshai/hermesh/gen/go/hermesh/session/v1"
	"github.com/hermeshai/hermesh/internal/runtime"
)

func (d *Driver) GenerateTitle(ctx context.Context, cfg *sessionv1.ProviderInstanceConfig, req runtime.TitleGenRequest) (runtime.TitleGenResult, error) {
	bin := d.resolveBinary(cfg)
	if !runtime.Exists(bin) {
		return runtime.TitleGenResult{}, errors.New("codex CLI not found")
	}
	tmpDir, err := os.MkdirTemp("", "hermesh-codex-title-")
	if err != nil {
		return runtime.TitleGenResult{}, err
	}
	defer os.RemoveAll(tmpDir)

	schemaPath := filepath.Join(tmpDir, "schema.json")
	outPath := filepath.Join(tmpDir, "output.json")
	if err := os.WriteFile(schemaPath, []byte(runtime.TitleGenSchema), 0o600); err != nil {
		return runtime.TitleGenResult{}, err
	}

	var imageArgs []string
	for i, img := range req.Images {
		if !strings.HasPrefix(strings.ToLower(img.MimeType), "image/") {
			continue
		}
		p := img.Path
		if p == "" && len(img.Data) > 0 {
			p = filepath.Join(tmpDir, fmt.Sprintf("img_%d", i))
			if os.WriteFile(p, img.Data, 0o600) != nil {
				continue
			}
		}
		if p != "" {
			imageArgs = append(imageArgs, "--image", p)
		}
	}

	var instEnv map[string]string
	if cfg != nil {
		instEnv = cfg.Env
	}
	env := runtime.BuildEnv(d.PathEnv, instEnv)
	modelHint := strings.TrimSpace(req.ModelHint)
	if modelHint == "default" {
		modelHint = ""
	}

	runAttempt := func(model string) ([]byte, error) {
		_ = os.Remove(outPath)
		args := []string{
			"exec",
			"--ephemeral",
			"--skip-git-repo-check",
			"-s", "read-only",
			"--config", "features.connectors=false",
			"--config", "features.plugins=false",
			"--config", "features.apps=false",
			"--config", "features.codex_hooks=false",
			"--config", "features.hooks=false",
			"--config", `model_reasoning_effort="low"`,
		}
		if model != "" {
			args = append(args, "--model", model)
		}
		args = append(args,
			"--output-schema", schemaPath,
			"--output-last-message", outPath,
		)
		args = append(args, imageArgs...)
		args = append(args, "-")

		stdout, stderr, err := runtime.RunCommandInput(ctx, bin, args, tmpDir, env, req.Prompt)
		if err != nil {
			detail := strings.TrimSpace(string(stderr))
			if detail == "" {
				detail = strings.TrimSpace(string(stdout))
			}
			if detail != "" {
				return nil, fmt.Errorf("codex title exec: %s", detail)
			}
			return nil, err
		}
		rawBytes, err := os.ReadFile(outPath)
		if err != nil || len(bytes.TrimSpace(rawBytes)) == 0 {
			rawBytes = stdout
		}
		return rawBytes, nil
	}

	rawBytes, err := runAttempt(modelHint)
	if err != nil && modelHint != "" && ctx.Err() == nil {
		rawBytes, err = runAttempt("")
	}
	if err != nil {
		return runtime.TitleGenResult{}, err
	}
	return runtime.ParseTitleGenOutput(string(rawBytes))
}
