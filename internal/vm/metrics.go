package vm

import (
	"bufio"
	"encoding/json"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/coffeeinit/koto/internal/cli"
	"github.com/coffeeinit/koto/internal/errs"
	"github.com/coffeeinit/koto/internal/fc"
	"github.com/coffeeinit/koto/internal/util"
)

// Firecracker metrics file management.
//
// Firecracker has no GET /metrics: PUT /metrics names a file and
// Firecracker appends one JSON record to it on each flush (periodic,
// and on the FlushMetrics action). Koto owns that file per VM at
// $KOTO_HOME/vms/<name>/metrics.json (MetricsPath): the supervisor
// prepares it before launch (rotating an oversized file to
// metrics.json.1) and configures it via PUT /metrics before
// InstanceStart. The commands below flush (when running) and read the
// latest record; they never fabricate metrics for a VM that has none.

// MetricsMaxBytes is the rotation threshold for a VM metrics file.
const MetricsMaxBytes = 16 << 20

// PrepareMetricsFile ensures the VM directory and metrics file exist,
// rotating an oversized file to metrics.json.1 (one generation kept).
// Called by the supervisor before Firecracker starts; the file is
// appended to across restarts below the threshold.
func PrepareMetricsFile(name string) error {
	return prepareMetricsFile(name, MetricsMaxBytes)
}

func prepareMetricsFile(name string, maxBytes int64) error {
	path := MetricsPath(name)
	custom := false
	if rec, err := ReadRecord(name); err == nil {
		path = MetricsPathOf(rec)
		custom = path != MetricsPath(name)
	}
	if err := os.MkdirAll(Dir(name), 0o700); err != nil {
		return errs.Fail(errs.ExitFailed, "metrics dir: %v", err)
	}
	if custom {
		// User-chosen file (firecracker start --metrics-path): ensure
		// it exists, but do not rotate or replace it.
		f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			return errs.Fail(errs.ExitFailed, "metrics file %s: %v", path, err)
		}
		return f.Close()
	}
	// A jailed previous run leaves a symlink into the chroot; replace it
	// with a regular file so rotation/append semantics stay local. The
	// supervisor re-links it when the next run is jailed.
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		_ = os.Remove(path)
	}
	if info, err := os.Stat(path); err == nil && info.Size() > maxBytes {
		_ = os.Remove(path + ".1")
		if err := os.Rename(path, path+".1"); err != nil {
			return errs.Fail(errs.ExitFailed, "rotate metrics file: %v", err)
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return errs.Fail(errs.ExitFailed, "metrics file: %v", err)
	}
	return f.Close()
}

// LatestMetrics returns the most recent (last non-empty) record in the
// VM metrics file.
func LatestMetrics(name string) (string, error) {
	path := MetricsPath(name)
	if rec, err := ReadRecord(name); err == nil {
		path = MetricsPathOf(rec)
	}
	f, err := os.Open(path)
	if err != nil {
		return "", errs.Fail(errs.ExitNotFound,
			"no metrics file for vm %s at %s (metrics are written while the VM runs)", name, path)
	}
	defer f.Close()
	latest := ""
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
	for sc.Scan() {
		if line := strings.TrimSpace(sc.Text()); line != "" {
			latest = line
		}
	}
	if err := sc.Err(); err != nil {
		return "", errs.Fail(errs.ExitFailed, "read metrics file: %v", err)
	}
	if latest == "" {
		return "", errs.Fail(errs.ExitNotFound,
			"no metrics recorded yet for vm %s (%s is empty; start the VM or flush with: koto vm metrics flush %s)",
			name, path, name)
	}
	return latest, nil
}

// FlushMetrics asks a running VM's Firecracker to write a metrics
// record now (FlushMetrics action).
func FlushMetrics(v *KotoVM) error {
	if v.State != "running" && v.State != "paused" {
		return errs.Fail(errs.ExitFailed, "vm %s is %s; metrics can only be flushed while it runs", v.Name, v.State)
	}
	return fc.NewClient(APIPath(v.Name)).PutAction("FlushMetrics")
}

// FirecrackerMetrics flushes first when flush is set (or the VM is
// running, so the record is fresh), then returns the latest record.
// A flush failure on a running VM is returned, not hidden behind a
// stale record.
func FirecrackerMetrics(name string, flush bool) (string, error) {
	v, err := Load(name)
	if err != nil {
		return "", err
	}
	if flush || v.State == "running" || v.State == "paused" {
		if err := FlushMetrics(v); err != nil {
			return "", err
		}
	}
	return LatestMetrics(name)
}

// metricsConfigCmd implements koto vm metrics set|show VM [flags]:
// the PUT /metrics fields (metrics_path, emit_id, properties) persisted
// on the record, applied live when running, re-applied at boot.
func metricsConfigCmd(rest []string) error {
	verb := rest[0]
	if len(rest) < 2 {
		return errs.Fail(errs.ExitUsage, cli.UsageVmMetricsSet)
	}
	v, err := Load(rest[1])
	if err != nil {
		return err
	}
	if verb == "show" {
		if len(rest) != 2 {
			return errs.Fail(errs.ExitUsage, cli.UsageVmMetricsShow)
		}
		return printJSON(metricsShape(v))
	}
	var path string
	var emitID, clearProps bool
	var props []string
	fs := cli.NewFlags()
	fs.Str("metrics-path,path", &path)
	fs.Bool("emit-id", &emitID)
	fs.Slice("property,properties", &props)
	fs.Bool("clear-properties", &clearProps)
	args, err := fs.Parse(rest[2:], cli.UsageVmMetricsSet)
	if err != nil {
		return err
	}
	if len(args) != 0 || !fs.Seen("metrics-path,path,emit-id,property,properties,clear-properties") {
		return errs.Fail(errs.ExitUsage, cli.UsageVmMetricsSet)
	}
	orig, err := cloneVM(v)
	if err != nil {
		return err
	}
	cfg := MetricsConfig{}
	if v.Metrics != nil {
		cfg = *v.Metrics
		if cfg.Properties != nil {
			copied := map[string]string{}
			for k, val := range cfg.Properties {
				copied[k] = val
			}
			cfg.Properties = copied
		}
	}
	if fs.Seen("metrics-path,path") {
		cfg.MetricsPath = path // "" resets to the koto-managed default
	}
	if fs.Seen("emit-id") {
		cfg.EmitID = emitID
	}
	if clearProps {
		cfg.Properties = nil
	}
	for _, p := range props {
		k, val, ok := strings.Cut(p, "=")
		if !ok || k == "" {
			return errs.Fail(errs.ExitUsage, "invalid --property %q (want KEY=VALUE)", p)
		}
		if cfg.Properties == nil {
			cfg.Properties = map[string]string{}
		}
		if val == "" {
			delete(cfg.Properties, k)
		} else {
			cfg.Properties[k] = val
		}
	}
	if len(cfg.Properties) == 0 {
		cfg.Properties = nil
	}
	v.Metrics = &cfg
	if err := recordBeforeAPI(v, orig, isLive(v), func() error {
		return fc.NewClient(APIPath(v.Name)).PutMetrics(fcMetrics(v))
	}); err != nil {
		return err
	}
	util.Outf("%s", v.Name)
	return nil
}

// MetricsCmd implements koto vm metrics NAME [--watch] [--interval S]
// [-o FILE] and koto vm metrics export NAME -o FILE. It prints the
// latest Firecracker metrics record (JSON) from the VM metrics file,
// flushing first when the VM is running.
func MetricsCmd(rest []string, export bool) error {
	if !export && len(rest) > 0 && (rest[0] == "set" || rest[0] == "show") {
		return metricsConfigCmd(rest)
	}
	var output string
	var watch, asJSON bool
	_ = asJSON
	var interval int
	fs := cli.NewFlags()
	fs.Bool("watch", &watch)
	fs.Bool("json", &asJSON)
	fs.Int("interval", &interval)
	fs.Str("o,output", &output)
	args, err := fs.Parse(rest, cli.UsageVmMetrics)
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return errs.Fail(errs.ExitUsage, cli.UsageVmMetrics72F9)
	}
	if interval < 0 {
		return errs.Fail(errs.ExitUsage, "invalid --interval %d (seconds, >= 1 with --watch)", interval)
	}
	if export && watch {
		return errs.Fail(errs.ExitUsage, "--watch cannot be combined with metrics export")
	}
	name := args[0]
	if watch {
		if interval == 0 {
			interval = 5
		}
		return watchMetrics(name, time.Duration(interval)*time.Second)
	}
	line, err := FirecrackerMetrics(name, false)
	if err != nil {
		return err
	}
	if output != "" {
		if err := os.WriteFile(output, []byte(line+"\n"), 0o600); err != nil {
			return errs.Fail(errs.ExitFailed, "%v", err)
		}
		util.Outf("%s", output)
		return nil
	}
	if asJSON {
		var v any
		if err := json.Unmarshal([]byte(line), &v); err == nil {
			b, _ := json.MarshalIndent(v, "", "  ")
			util.Outf("%s", string(b))
			return nil
		}
	}
	util.Outf("%s", line)
	return nil
}

// watchMetrics prints a fresh metrics record every interval until
// interrupted (Ctrl-C / SIGTERM).
func watchMetrics(name string, interval time.Duration) error {
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	defer signal.Stop(stop)
	for {
		line, err := FirecrackerMetrics(name, false)
		if err != nil {
			return err
		}
		util.Outf("%s", line)
		select {
		case <-stop:
			return nil
		case <-time.After(interval):
		}
	}
}
