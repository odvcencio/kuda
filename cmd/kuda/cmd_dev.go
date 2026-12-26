package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/odvcencio/kuda/devserver"
)

func cmdDev(args []string) error {
	return runKDMServer("dev", true, args)
}

func cmdServe(args []string) error {
	return runKDMServer("serve", false, args)
}

func runKDMServer(cmdName string, devMode bool, args []string) error {
	fs := flag.NewFlagSet(cmdName, flag.ContinueOnError)
	addr := fs.String("addr", "127.0.0.1:8080", "listen host:port")
	noVerify := fs.Bool("no-verify", false, "skip formal verification (not recommended for production)")
	entryComp := fs.String("entry", "", "root .kdm component override")
	pos, _, err := parseInterspersedMulti(fs, args)
	if err != nil {
		return err
	}
	entry := "."
	if len(pos) > 0 {
		entry = pos[0]
	}

	srv, err := devserver.New(devserver.Options{
		EntryPath:      entry,
		Addr:           *addr,
		DevMode:        devMode,
		Verify:         !*noVerify,
		EntryComponent: *entryComp,
	})
	if err != nil {
		return err
	}

	snap := srv.Snapshot()
	modeLabel := "prod"
	if devMode {
		modeLabel = "dev"
	}
	fmt.Printf("kuda %s (%s) listening on http://%s\n", cmdName, modeLabel, srv.Addr())
	if snap != nil {
		fmt.Printf("  entry:    %s (component=%s verified=%v)\n", snap.EntryPath, snap.EntryComponent, snap.Verified)
		if snap.Error != "" {
			fmt.Fprintf(os.Stderr, "  diag:     %s\n", snap.Error)
		}
		for _, pr := range snap.Proofs {
			fmt.Printf("  proof:    %s verified=%v states=%d edges=%d lean_cst=%v wasm_sri=%s\n",
				pr.Component, pr.Verified, pr.StatesExplored, pr.TransitionsExplored, pr.LeanCSTValid, pr.WasmSRI)
		}
	}
	fmt.Printf("  routes:   /  /_kuda/proof.json  /webmcp.json")
	if devMode {
		fmt.Printf("  /_kuda/events")
	}
	fmt.Println()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return srv.ListenAndServe(ctx)
}
