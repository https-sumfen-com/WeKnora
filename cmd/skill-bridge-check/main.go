// A narrowly scoped integration probe. Host processes only orchestrate Docker;
// pip, npm, references and scripts run in newly created network=none containers.
package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/skillbridge"
	"github.com/Tencent/WeKnora/internal/skillbundle"
)

func docker(ctx context.Context, input io.Reader, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Stdin = input
	var out, diagnostic bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &diagnostic
	if err := cmd.Run(); err != nil {
		// Only this fixed, credential-free fixture may include bounded diagnostics.
		return "", fmt.Errorf("Docker probe operation %s failed: %w (%s)", args[0], err, diagnostic.String()[:min(diagnostic.Len(), 1024)])
	}
	return strings.TrimSpace(out.String()), nil
}
func create(ctx context.Context, name, image string, withProxy bool) (string, error) {
	args := []string{"create", "--name", name, "--label", "weknora.personal.probe=true", "--network", "none", "--read-only", "--cap-drop", "ALL", "--security-opt", "no-new-privileges", "--memory", "384m", "--memory-swap", "384m", "--cpus", "0.5", "--pids-limit", "128", "--tmpfs", "/tmp:rw,nosuid,nodev,noexec,size=128m,mode=1777", "--tmpfs", "/workspace:rw,nosuid,nodev,noexec,size=192m,mode=1777", "--tmpfs", "/opt/weknora/tenant/skills:rw,exec,nosuid,nodev,size=256m,mode=1777"}
	if withProxy {
		args = append(args, "--tmpfs", "/run/weknora-personal:rw,exec,nosuid,nodev,size=16m,uid=0,gid=0,mode=0755")
	}
	args = append(args, "--entrypoint", "sleep", image, "infinity")
	return docker(ctx, nil, args...)
}
func shell(ctx context.Context, id, command string, input io.Reader) (string, error) {
	return docker(ctx, input, "exec", "-i", "--user", "1000", "--env", "PATH=/opt/weknora/tenant/skills/dependency-fixture/.weknora/runtime/bin:/usr/local/bin:/usr/bin:/bin", "--env", "HOME=/tmp", "--env", "PIP_CONFIG_FILE=/dev/null", "--env", "PIP_DISABLE_PIP_VERSION_CHECK=1", "--env", "NPM_CONFIG_USERCONFIG=/dev/null", "--env", "NPM_CONFIG_GLOBALCONFIG=/etc/weknora-empty-global-npmrc", id, "/bin/bash", "--noprofile", "--norc", "-e", "-c", command)
}

func seedPrivateNode(ctx context.Context, id string, fetcher skillbridge.Fetcher, staging skillbridge.RuntimeStaging) error {
	lock, err := skillbridge.ResolveNodeRuntime(ctx, fetcher, "linux/amd64")
	if err != nil {
		return fmt.Errorf("private Node resolution failed: %w", err)
	}
	fmt.Printf("private_node_runtime_resolved node=%s npm=%s\n", lock.Node.Version, lock.NPM.Version)
	if _, err := shell(ctx, id, "mkdir -p /opt/weknora/tenant/skills/dependency-fixture/.weknora/runtime", nil); err != nil {
		return err
	}
	reader, writer := io.Pipe()
	defer reader.Close()
	finished := make(chan error, 1)
	go func() {
		err := skillbridge.WriteNodeRuntime(ctx, fetcher, lock, writer, staging)
		writer.CloseWithError(err)
		finished <- err
	}()
	_, extractErr := shell(ctx, id, "tar -C /opt/weknora/tenant/skills/dependency-fixture/.weknora/runtime -xf -", reader)
	reader.CloseWithError(extractErr)
	if err := <-finished; err != nil {
		return fmt.Errorf("private Node integrity/extraction failed: %w", err)
	}
	if extractErr != nil {
		return extractErr
	}
	_, err = shell(ctx, id, "node --version && npm --version", nil)
	if err == nil {
		fmt.Printf("private_node_runtime_verified node=%s npm=%s\n", lock.Node.Version, lock.NPM.Version)
	}
	return err
}
func transfer(ctx context.Context, from, source, to, destination string) error {
	if _, err := shell(ctx, to, "mkdir -p "+destination, nil); err != nil {
		return err
	}
	src := exec.CommandContext(ctx, "docker", "exec", "--user", "1000", from, "tar", "-C", source, "-cf", "-", ".")
	dst := exec.CommandContext(ctx, "docker", "exec", "-i", "--user", "1000", to, "tar", "-C", destination, "-xf", "-")
	reader, writer := io.Pipe()
	src.Stdout = writer
	dst.Stdin = reader
	if err := dst.Start(); err != nil {
		return err
	}
	err := src.Run()
	writer.CloseWithError(err)
	other := dst.Wait()
	reader.Close()
	if err != nil {
		return errors.New("dependency probe cache export failed")
	}
	if other != nil {
		return errors.New("dependency probe cache import failed")
	}
	return nil
}
func run(ctx context.Context, image, helper string) error {
	if !strings.Contains(image, "@sha256:") {
		return errors.New("probe requires a digest-pinned existing sandbox image")
	}
	info, err := os.Stat(helper)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 16<<20 {
		return errors.New("invalid platform proxy helper")
	}
	suffix := fmt.Sprint(time.Now().UnixNano())
	privateRoot, err := os.MkdirTemp(filepath.Dir(helper), ".probe-store-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(privateRoot) // Only this probe's newly-created private directory.
	store, err := skillbundle.NewLocalStore(privateRoot, skillbundle.StoreLimits{ObjectBytes: 512 << 20, AccountBytes: 2 << 30, TotalBytes: 8 << 30}, func(context.Context) string { return "probe" })
	if err != nil {
		return err
	}
	defer store.Close()
	staging := func(ctx context.Context, limit int64) (*skillbundle.StagedFile, error) {
		return store.Stage(ctx, "dependency-fixture", suffix, limit)
	}
	download, err := create(ctx, "weknora-personal-download-probe-"+suffix, image, true)
	if err != nil {
		return err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, _ = docker(cleanup, nil, "rm", "-f", download)
	}()
	if _, err := docker(ctx, nil, "start", download); err != nil {
		return err
	}
	binary, err := os.Open(helper)
	if err != nil {
		return err
	}
	defer binary.Close()
	// Docker archive uploads reject a read-only rootfs even when the target
	// lives on writable tmpfs. Seed through an explicit root exec instead;
	// never weaken the container's read-only policy to make uploads work.
	if _, err := docker(ctx, binary, "exec", "-i", "--user", "0", download, "/bin/sh", "-c", "umask 077; dd of=/run/weknora-personal/proxy status=none && chmod 555 /run/weknora-personal/proxy"); err != nil {
		return err
	}
	proxyCtx, proxyCancel := context.WithCancel(ctx)
	defer proxyCancel()
	cmd := exec.CommandContext(proxyCtx, "docker", "exec", "-i", "--user", "65534", download, "/run/weknora-personal/proxy")
	input, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	defer input.Close()
	output, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	defer func() { proxyCancel(); _ = cmd.Wait() }()
	ready := make(chan struct{})
	bridgeError := make(chan error, 1)
	fetcher := skillbridge.NewPackageFetcher()
	go func() {
		buffered := bufio.NewReader(output)
		hello, err := buffered.ReadBytes('\n')
		if err != nil {
			bridgeError <- errors.New("platform helper did not start")
			return
		}
		if strings.TrimSpace(string(hello)) != `{"ready":true}` {
			// This probe supplies no user files or credentials. Bound the
			// diagnostic to the trusted helper's initial protocol bytes only.
			bridgeError <- fmt.Errorf("unexpected platform helper handshake prefix: %x", hello[:min(len(hello), 96)])
			return
		}
		bridgeError <- skillbridge.Controller(proxyCtx, io.MultiReader(bytes.NewReader(hello), buffered), input, fetcher, ready)
	}()
	select {
	case <-ready:
	case err := <-bridgeError:
		return fmt.Errorf("dependency bridge startup failed: %w", err)
	case <-ctx.Done():
		return ctx.Err()
	}
	negative := `python3 - <<'PY'
import socket
for host,port in [('1.1.1.1',443),('172.16.1.122',18080),('169.254.169.254',80),('127.0.0.1',2376)]:
    try:
        s=socket.create_connection((host,port),timeout=1);s.close()
    except OSError:
        continue
    raise SystemExit('UNEXPECTED DIRECT NETWORK ACCESS')
print('download_direct_network_denied')
PY`
	checked, err := shell(ctx, download, negative, nil)
	if err != nil {
		return err
	}
	fmt.Println(checked)
	if _, err := shell(ctx, download, "mkdir -p /workspace/wheels /workspace/npm-cache /workspace/node && python3 -m pip download --only-binary=:all: --no-deps --dest /workspace/wheels --index-url http://127.0.0.1:8080/pypi/simple/ --trusted-host 127.0.0.1 six==1.17.0", nil); err != nil {
		return err
	}
	fmt.Println("controlled_python_wheel_download_passed")
	if err := seedPrivateNode(ctx, download, fetcher, staging); err != nil {
		return err
	}
	if _, err := shell(ctx, download, `printf '%s' '{"name":"probe","version":"1.0.0","dependencies":{"ms":"2.1.3"}}' > /workspace/node/package.json; cd /workspace/node && npm install --ignore-scripts --no-audit --no-fund --cache /workspace/npm-cache --registry http://127.0.0.1:8080/npm/`, nil); err != nil {
		return err
	}
	fmt.Println("controlled_node_package_download_passed")
	runtime, err := create(ctx, "weknora-personal-runtime-probe-"+suffix, image, false)
	if err != nil {
		return err
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, _ = docker(cleanup, nil, "rm", "-f", runtime)
	}()
	if _, err := docker(ctx, nil, "start", runtime); err != nil {
		return err
	}
	for _, item := range [][2]string{{"/workspace/wheels", "/tmp/wheels"}, {"/workspace/npm-cache", "/tmp/npm-cache"}, {"/workspace/node", "/opt/weknora/tenant/skills/dependency-fixture"}, {"/opt/weknora/tenant/skills/dependency-fixture/.weknora", "/opt/weknora/tenant/skills/dependency-fixture/.weknora"}} {
		if err := transfer(ctx, download, item[0], runtime, item[1]); err != nil {
			return err
		}
	}
	if _, err := shell(ctx, runtime, `cd /opt/weknora/tenant/skills/dependency-fixture && python3 -m venv --copies .venv && .venv/bin/pip install --no-index --find-links /tmp/wheels six==1.17.0 && rm -r node_modules && npm ci --offline --ignore-scripts --no-audit --no-fund --cache /tmp/npm-cache`, nil); err != nil {
		return err
	}
	fmt.Println("offline_python_and_node_dependency_install_passed")
	script := `cd /opt/weknora/tenant/skills/dependency-fixture && mkdir -p references /workspace/output && printf 'crop,cost\nrice,125\n' > references/input.csv && .venv/bin/python - <<'PY'
import csv,six,pathlib,socket
assert six.__version__=='1.17.0'
rows=list(csv.DictReader(open('references/input.csv')))
pathlib.Path('/workspace/output/python.csv').write_text('total\n'+str(sum(int(x['cost']) for x in rows))+'\n')
try:
    socket.create_connection(('127.0.0.1',8080),timeout=1)
    raise AssertionError('runtime has a download proxy')
except OSError:
    pass
print('python_reference_and_output_passed')
PY
node - <<'JS'
const fs=require('fs'); const ms=require('ms');
if(ms('2h')!==7200000 || !fs.readFileSync('references/input.csv','utf8').includes('rice')) process.exit(1);
fs.writeFileSync('/workspace/output/node.txt',String(ms('2h'))+'\n');
console.log('node_reference_and_output_passed');
JS
cat /workspace/output/python.csv /workspace/output/node.txt`
	result, err := shell(ctx, runtime, script, nil)
	if err != nil {
		return err
	}
	fmt.Println(result)
	checked, err = shell(ctx, runtime, negative, nil)
	if err != nil {
		return err
	}
	fmt.Println(strings.ReplaceAll(checked, "download_", "runtime_"))
	return nil
}
func main() {
	image := flag.String("image", "", "existing digest-pinned sandbox image")
	helper := flag.String("helper", "", "trusted Linux proxy binary")
	flag.Parse()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	if err := run(ctx, *image, *helper); err != nil {
		fmt.Fprintln(os.Stderr, "isolated_dependency_bridge_probe_failed:", err)
		os.Exit(1)
	}
	fmt.Println("isolated_dependency_bridge_probe_passed")
}
