// Isolated acceptance probe for the production Docker Engine adapter. It never
// loads app/database credentials and creates only token-labelled test resources.
package main

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/sandbox"
	"github.com/Tencent/WeKnora/internal/skillbridge"
	"github.com/Tencent/WeKnora/internal/skillbundle"
	"github.com/google/uuid"
)

func fixture() ([]byte, error) {
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	for _, f := range [][2]string{{"SKILL.md", "---\nname: engine-fixture\ndescription: engine probe\n---\nRead references/input.csv\n"}, {"references/input.csv", "crop,cost\nrice,125\n"}} {
		if err := w.WriteHeader(&tar.Header{Name: f[0], Size: int64(len(f[1])), Mode: 0o644, Typeflag: tar.TypeReg}); err != nil {
			return nil, err
		}
		if _, err := io.WriteString(w, f[1]); err != nil {
			return nil, err
		}
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func run(ctx context.Context, image, helper string) (resultErr error) {
	engine, err := sandbox.NewPersonalBuildEngine(&sandbox.Config{Type: sandbox.SandboxTypeDocker, PlatformManaged: true, DockerHost: os.Getenv("DOCKER_HOST"), DockerImage: image, DockerNetworkMode: "none"}, image)
	if err != nil {
		return err
	}
	taskID, token := uuid.NewString(), uuid.NewString()
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		if err := engine.Cleanup(cleanup, taskID, token); err != nil {
			resultErr = errors.Join(resultErr, errors.New("probe cleanup could not be confirmed"))
		}
	}()
	download, err := engine.Create(ctx, taskID, token, true)
	if err != nil {
		return err
	}
	binary, err := os.Open(helper)
	if err != nil {
		return err
	}
	defer binary.Close()
	stopBridge, err := download.StartDownloadBridge(ctx, binary, skillbridge.NewPackageFetcher())
	if err != nil {
		return err
	}
	defer stopBridge()
	if err := download.Stream(ctx, "1000", []string{"/bin/bash", "-ec", "mkdir -p /workspace/wheels && python3 -m pip download --only-binary=:all: --no-deps --dest /workspace/wheels --index-url http://127.0.0.1:8080/pypi/simple/ --trusted-host 127.0.0.1 six==1.17.0"}, nil, nil, nil); err != nil {
		return err
	}
	stopBridge()
	archive, err := download.FreezeAndArchive(ctx, "/workspace")
	if err != nil {
		return err
	}
	// Only a fixed tiny wheel fixture; production cache exports require their
	// own streaming validator, not this probe's in-memory inspection.
	cache, err := io.ReadAll(io.LimitReader(archive, (8<<20)+1))
	archive.Close()
	if err != nil || len(cache) > 8<<20 {
		return errors.New("probe cache exceeds bound")
	}
	var normalized bytes.Buffer
	if _, err := skillbundle.NormalizeDownloads(ctx, bytes.NewReader(cache), &normalized); err != nil {
		return err
	}
	cache = normalized.Bytes()
	r := tar.NewReader(bytes.NewReader(cache))
	found := false
	for {
		h, err := r.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if strings.Contains(h.Name, "six-1.17.0") && h.Typeflag == tar.TypeReg {
			found = true
		}
	}
	if !found {
		return errors.New("frozen tmpfs archive did not contain the downloaded wheel")
	}
	fmt.Println("engine_bridge_and_frozen_tmpfs_export_passed")
	if err := download.Remove(ctx); err != nil {
		return err
	}
	offline, err := engine.Create(ctx, taskID, token, false)
	if err != nil {
		return err
	}
	root := sandbox.SkillsImageRoot + "/engine-fixture"
	if err := offline.Stream(ctx, "1000", []string{"mkdir", "-p", root, "/workspace/output", "/tmp/downloads"}, nil, nil, nil); err != nil {
		return err
	}
	files, err := fixture()
	if err != nil {
		return err
	}
	if err := offline.Stream(ctx, "1000", []string{"tar", "-C", root, "-xf", "-"}, nil, bytes.NewReader(files), nil); err != nil {
		return err
	}
	if err := offline.Stream(ctx, "1000", []string{"tar", "-C", "/tmp/downloads", "-xf", "-"}, nil, bytes.NewReader(cache), nil); err != nil {
		return err
	}
	var output bytes.Buffer
	script := "cd " + sandbox.ShellQuote(root) + " && python3 -m venv --copies .venv && .venv/bin/python -m pip install --no-index --find-links /tmp/downloads/wheels six==1.17.0 && .venv/bin/python -c \"import six,csv,pathlib; assert six.__version__=='1.17.0'; total=sum(int(row['cost']) for row in csv.DictReader(open('references/input.csv'))); assert total==125; pathlib.Path('/workspace/output/result.csv').write_text('total\\n125\\n'); print('engine_offline_fixture_passed')\""
	if err := offline.Stream(ctx, "1000", []string{"/bin/bash", "-ec", script}, nil, nil, &output); err != nil {
		return err
	}
	if !strings.Contains(output.String(), "engine_offline_fixture_passed") {
		return errors.New("offline fixture did not run")
	}
	fmt.Println("engine_offline_fixture_passed")
	prepared, err := offline.FreezeAndArchive(ctx, root)
	if err != nil {
		return err
	}
	defer prepared.Close()
	privateRoot, err := os.MkdirTemp(filepath.Dir(helper), ".engine-probe-store-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(privateRoot)
	store, err := skillbundle.NewLocalStore(privateRoot, skillbundle.StoreLimits{ObjectBytes: 512 << 20, AccountBytes: 2 << 30, TotalBytes: 8 << 30}, func(context.Context) string { return "engine-probe" })
	if err != nil {
		return err
	}
	defer store.Close()
	reader, writer := io.Pipe()
	defer reader.Close()
	done := make(chan error, 1)
	go func() {
		_, err := skillbundle.NormalizePrepared(ctx, prepared, writer, "engine-fixture")
		writer.CloseWithError(err)
		done <- err
	}()
	object, storeErr := store.Put(ctx, "engine-fixture", "prepared", reader, token)
	reader.CloseWithError(storeErr)
	if err := <-done; err != nil {
		return err
	}
	if storeErr != nil {
		return storeErr
	}
	verified, err := store.Open(ctx, *object)
	if err != nil {
		return err
	}
	verified.Close()
	fmt.Println("engine_frozen_prepared_artifact_verified")
	return nil
}

func main() {
	image := flag.String("image", "", "existing digest-pinned image")
	helper := flag.String("helper", "", "trusted platform proxy binary")
	flag.Parse()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if err := run(ctx, *image, *helper); err != nil {
		fmt.Fprintln(os.Stderr, "personal_build_engine_probe_failed:", err)
		os.Exit(1)
	}
	fmt.Println("personal_build_engine_probe_passed")
}
