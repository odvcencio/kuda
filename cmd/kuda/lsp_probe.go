package main

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/odvcencio/kuda/lsp"
)

func runLSPProbe(root string, asJSON bool, opts lsp.ProbeOptions) (int, error) {
	info, err := os.Stat(root)
	if err != nil && !os.IsNotExist(err) {
		return 1, err
	}
	opts.WorkspaceReady = err == nil && info.IsDir()
	report, err := lsp.ProbeDefault(opts)
	if err != nil {
		// Offline probes can only fail while reading the client options.
		return 2, err
	}
	if asJSON {
		err = json.NewEncoder(os.Stdout).Encode(report)
	} else {
		_, err = fmt.Print(lsp.FormatProbeText(report))
	}
	if err != nil || opts.Strict && !report.StrictOK {
		return 1, err
	}
	return 0, nil
}
