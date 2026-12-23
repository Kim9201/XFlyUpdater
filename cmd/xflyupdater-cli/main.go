// Command xflyupdater-cli is the release-side CLI for XFlyUpdater.
// It publishes immutable versions, generates and verifies deltas, and serves
// a read-only update API. It is independent from the desktop client.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"xflyupdater/internal/repository"
	"xflyupdater/internal/updater"
)

const cliVersion = "1.0.0"

const usageText = `xflyupdater-cli ` + cliVersion + ` — XFlyUpdater release-side CLI

Usage:
  xflyupdater-cli init     --repo DIR
  xflyupdater-cli publish  --repo DIR --product ID --version X.Y.Z --dir PAYLOAD_DIR [options]
  xflyupdater-cli list     --repo DIR [--json]
  xflyupdater-cli verify   --repo DIR [--quick]
  xflyupdater-cli serve    --repo DIR [--addr 127.0.0.1:8787] [--max-hops 4]
  xflyupdater-cli version

Publish options:
  --name NAME          display name (defaults to product id for a new product)
  --summary TEXT       one-line description
  --kind KIND          icon/semantic kind, e.g. client, voice, app
  --launch REL_PATH    executable path inside the product directory
  --notes TEXT         release notes
  --channel CHANNEL    default: stable
  --os OS --arch ARCH  default: windows amd64
  --max-deltas N       direct deltas from the N newest releases (default 5; negative = all)

The publish command packs a deterministic full ZIP from --dir, verifies it by
extracting it again, builds deltas from older stored full archives, proves each
delta reconstructs the target tree, and only then commits the catalog.

HTTP API:
  GET /healthz
  GET /api/v1/products
  GET /api/v1/catalog
  GET /api/v1/check?product=xvoice&version=3.8.16[&treeDigest=...&channel=stable&platform=windows/amd64]
  GET|HEAD /api/v1/artifacts/{artifactId}    (supports Range and ETag)

Examples:
  xflyupdater-cli init --repo E:\releases
  xflyupdater-cli publish --repo E:\releases --product xvoice --name XVoice --kind voice --launch XVoice.exe --version 3.8.18 --dir E:\build\xvoice-3.8.18 --notes "fix"
  xflyupdater-cli verify --repo E:\releases
  xflyupdater-cli serve --repo E:\releases --addr 127.0.0.1:8787
`

func main() {
	enableConsoleUTF8()
	if len(os.Args) == 1 {
		os.Exit(runInteractive(os.Stdin, os.Stdout, os.Stderr))
	}
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		fmt.Fprint(stdout, usageText)
		return 0
	}
	var code int
	switch args[0] {
	case "version", "--version":
		fmt.Fprintf(stdout, "XFlyUpdaterCLI %s\n", cliVersion)
		code = 0
	case "init":
		code = runInit(args[1:], stdout, stderr)
	case "publish":
		code = runPublish(args[1:], stdout, stderr)
	case "list":
		code = runList(args[1:], stdout, stderr)
	case "verify":
		code = runVerify(args[1:], stdout, stderr)
	case "serve":
		code = runServe(args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "unknown command %q\n\n", args[0])
		code = 2
	}
	return code
}

func newFlagSet(name string, stderr io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet("xflyupdater-cli "+name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	return fs
}

func parseFlags(fs *flag.FlagSet, args []string, stderr io.Writer) (bool, int) {
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return false, 0
		}
		return false, 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(stderr, "unexpected positional arguments: %s\n", strings.Join(fs.Args(), " "))
		return false, 2
	}
	return true, 0
}

func runInit(args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("init", stderr)
	repoDir := fs.String("repo", "xfs-release-repo", "repository directory to create")
	if ok, code := parseFlags(fs, args, stderr); !ok {
		return code
	}
	repo, err := repository.Init(*repoDir)
	if err != nil {
		fmt.Fprintln(stderr, "init failed:", err)
		return 1
	}
	fmt.Fprintf(stdout, "Initialized release repository at %s\n", repo.Dir)
	return 0
}

func runPublish(args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("publish", stderr)
	repoDir := fs.String("repo", "xfs-release-repo", "repository directory")
	product := fs.String("product", "", "product id (lowercase letters, digits, hyphen)")
	name := fs.String("name", "", "display name")
	summary := fs.String("summary", "", "short description")
	kind := fs.String("kind", "", "product kind/icon (client, voice, app)")
	version := fs.String("version", "", "dotted numeric version")
	source := fs.String("dir", "", "directory whose regular files become the immutable payload")
	notes := fs.String("notes", "", "release notes")
	channel := fs.String("channel", "stable", "release channel")
	goos := fs.String("os", "windows", "target operating system")
	arch := fs.String("arch", "amd64", "target architecture")
	launch := fs.String("launch", "", "executable path relative to install directory")
	maxDeltas := fs.Int("max-deltas", 5, "generate deltas from the N newest previous releases; negative = all")
	if ok, code := parseFlags(fs, args, stderr); !ok {
		return code
	}
	repo, err := repository.Open(*repoDir)
	if err != nil {
		fmt.Fprintln(stderr, "publish failed:", err)
		return 1
	}
	result, err := repo.Publish(repository.PublishOptions{ProductID: *product, Name: *name, Summary: *summary, Kind: *kind, Version: *version, Channel: *channel, OS: *goos, Arch: *arch, SourceDir: *source, Notes: *notes, LaunchExecutable: *launch, MaxDeltas: *maxDeltas})
	if err != nil {
		fmt.Fprintln(stderr, "publish failed:", err)
		return 1
	}
	release := result.Release
	fmt.Fprintf(stdout, "Published %s %s\n", *product, release.Version)
	fmt.Fprintf(stdout, "  release:  %s\n", release.ID)
	fmt.Fprintf(stdout, "  tree:     %s\n", release.TreeDigest)
	fmt.Fprintf(stdout, "  files:    %d regular files\n", len(release.Files))
	full, _ := repository.ArtifactsForTarget(repo, *product, release.ID)
	fmt.Fprintf(stdout, "  full:     %s  %s  %s\n", full.Full.ID, humanBytes(result.FullBytes), full.Full.SHA256)
	for _, artifact := range release.Artifacts {
		if artifact.Kind == updater.KindDelta {
			fmt.Fprintf(stdout, "  delta:    %s  %s  %s\n", artifact.ID, humanBytes(artifact.Size), artifact.SHA256)
		}
	}
	fmt.Fprintf(stdout, "  catalog:  %s\n", result.CatalogPath)
	fmt.Fprintf(stdout, "  deltas:   %d generated, %d skipped as not cheaper than full\n", result.DeltaCount, result.SkippedDeltas)
	return 0
}

func humanBytes(n int64) string {
	if n >= 1<<20 {
		return fmt.Sprintf("%.2f MiB", float64(n)/float64(1<<20))
	}
	if n >= 1<<10 {
		return fmt.Sprintf("%.2f KiB", float64(n)/float64(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

func runList(args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("list", stderr)
	repoDir := fs.String("repo", "xfs-release-repo", "repository directory")
	asJSON := fs.Bool("json", false, "emit catalog JSON")
	if ok, code := parseFlags(fs, args, stderr); !ok {
		return code
	}
	repo, err := repository.Open(*repoDir)
	if err != nil {
		fmt.Fprintln(stderr, "list failed:", err)
		return 1
	}
	if *asJSON {
		encoder := json.NewEncoder(stdout)
		encoder.SetIndent("", "  ")
		encoder.SetEscapeHTML(false)
		if err := encoder.Encode(repo.Catalog); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		return 0
	}
	if len(repo.Catalog.Products) == 0 {
		fmt.Fprintf(stdout, "Repository %s is empty.\n", repo.Dir)
		return 0
	}
	fmt.Fprintf(stdout, "Repository %s\n", repo.Dir)
	for _, product := range repo.Catalog.Products {
		fmt.Fprintf(stdout, "\n%s  (%s)  %s/%s  channel=%s\n", product.Name, product.ID, product.Platform.OS, product.Platform.Arch, product.Channel)
		for _, release := range product.Releases {
			fmt.Fprintf(stdout, "  %-12s %-28s %s\n", release.Version, release.ID, release.PublishedAt.Format(time.RFC3339))
			full, _ := repository.ArtifactsForTarget(repo, product.ID, release.ID)
			fmt.Fprintf(stdout, "      full   %-10s %s\n", humanBytes(full.Full.Size), full.Full.ID)
			for _, delta := range full.Deltas {
				fmt.Fprintf(stdout, "      delta  %-10s %s\n", humanBytes(delta.Size), delta.ID)
			}
		}
	}
	return 0
}

func runVerify(args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("verify", stderr)
	repoDir := fs.String("repo", "xfs-release-repo", "repository directory")
	quick := fs.Bool("quick", false, "check hashes and metadata only; skip extracting archives and applying deltas")
	if ok, code := parseFlags(fs, args, stderr); !ok {
		return code
	}
	report, err := repository.Verify(*repoDir, !*quick)
	if err != nil {
		fmt.Fprintln(stderr, "verify failed:", err)
		return 1
	}
	mode := "deep: archives extracted and all deltas applied"
	if !report.DeepChecked {
		mode = "quick: hashes and metadata only"
	}
	fmt.Fprintf(stdout, "Repository OK: %s\n", filepath.Clean(*repoDir))
	fmt.Fprintf(stdout, "  products=%d releases=%d artifacts=%d full=%d delta=%d bytes=%d\n", report.Products, report.Releases, report.Artifacts, report.FullArchives, report.DeltaArchives, report.ArtifactBytes)
	fmt.Fprintf(stdout, "  check=%s\n", mode)
	return 0
}

func runServe(args []string, stdout, stderr io.Writer) int {
	fs := newFlagSet("serve", stderr)
	repoDir := fs.String("repo", "xfs-release-repo", "repository directory")
	addr := fs.String("addr", "127.0.0.1:8787", "listen address")
	maxHops := fs.Int("max-hops", 4, "maximum delta hops considered by /api/v1/check")
	if ok, code := parseFlags(fs, args, stderr); !ok {
		return code
	}
	if *maxHops <= 0 {
		fmt.Fprintln(stderr, "serve failed: --max-hops must be positive")
		return 2
	}
	if _, err := repository.Open(*repoDir); err != nil {
		fmt.Fprintln(stderr, "serve failed:", err)
		return 1
	}
	listener, err := net.Listen("tcp", *addr)
	if err != nil {
		fmt.Fprintln(stderr, "serve failed:", err)
		return 1
	}
	logger := log.New(stdout, "xflyupdater-cli ", log.LstdFlags)
	server := &http.Server{Handler: repository.NewHTTPHandler(*repoDir, *maxHops, logger), ReadHeaderTimeout: 5 * time.Second}
	stopped := make(chan struct{})
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-signals
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(ctx)
		close(stopped)
	}()
	logger.Printf("listening on http://%s (repository %s)", listener.Addr(), filepath.Clean(*repoDir))
	err = server.Serve(listener)
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintln(stderr, "serve failed:", err)
		return 1
	}
	signal.Stop(signals)
	return 0
}
