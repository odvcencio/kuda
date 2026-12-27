package main

import (
	"context"
	"flag"
	"os"
	"time"

	"github.com/odvcencio/kuda/emit/c23"
	"github.com/odvcencio/kuda/frontend"
	"github.com/odvcencio/kuda/mcp"
	"github.com/odvcencio/kuda/pkg"
)

func cmdMCP(args []string) error {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	bench := fs.Bool("allow-benchmarks", false, "allow native benchmark execution in a trusted workspace")
	workspace := fs.String("workspace", ".", "workspace directory for relative paths and kuda://spec")
	if err := fs.Parse(args); err != nil {
		return err
	}
	ftlcPath, _ := c23.FindFTLC()
	srv := mcp.NewServer(mcp.Options{
		Name:         "kuda",
		Version:      pkg.CompilerVersion,
		WorkspaceDir: *workspace, AllowBenchmarks: *bench,
		FTLCPath: ftlcPath,
		DoctorFunc: func() (any, error) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			return collectDoctorReport(ctx), nil
		},
		DiagLookupFunc: func(code string) (any, bool) {
			doc, ok := frontend.LookupDiag(code)
			if !ok {
				return nil, false
			}
			return doc, true
		},
		AllDiagsFunc: func() any {
			return frontend.AllDiagDocs()
		},
	})
	return srv.ServeStdio(os.Stdin, os.Stdout)
}
