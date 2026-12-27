package frontend

import "github.com/odvcencio/kuda/ir"

// NetCapability is shared by the full and incremental checkers.
func NetCapability(name string) ir.UsesRow {
	path, mode := "/net/tcp", ir.CapRW
	switch name {
	case "read", "read_timeout":
		mode = ir.CapRO
	case "write", "write_timeout":
		mode = ir.CapWO
	case "close", "local_port", "peer_addr":
		mode = ir.CapStat
	case "listen", "accept", "accept_timeout", "dial", "dial_timeout", "shutdown":
	case "udp_bind":
		path = "/net/udp"
	case "udp_send_to":
		path, mode = "/net/udp", ir.CapWO
	case "udp_recv_from":
		path, mode = "/net/udp", ir.CapRO
	case "poll":
		path, mode = "/net", ir.CapStat
	default:
		path = "/net"
	}
	return ir.UsesRow{Path: path, Mode: mode}
}

// ProcCapability returns the minimal Plan 9 capability required by a proc.* builtin.
func ProcCapability(name string) ir.UsesRow {
	if name == "run" {
		return ir.UsesRow{Path: "/proc", Mode: ir.CapExec}
	}
	return ir.UsesRow{Path: "/proc", Mode: ir.CapCtl}
}

var socketBuiltins = map[string]struct {
	result ir.Type
	params []ir.Type
}{
	"net::listen":         {ir.TyI32, []ir.Type{ir.TyStr}},
	"net::dial":           {ir.TyI32, []ir.Type{ir.TyStr}},
	"net::dial_timeout":   {ir.TyI32, []ir.Type{ir.TyStr, ir.TyU32}},
	"net::local_port":     {ir.TyU16, []ir.Type{ir.TyI32}},
	"net::accept":         {ir.TyI32, []ir.Type{ir.TyI32}},
	"net::accept_timeout": {ir.TyI32, []ir.Type{ir.TyI32, ir.TyU32}},
	"net::read":           {ir.TyUsize, []ir.Type{ir.TyI32, ir.TySliceMutU8}},
	"net::read_timeout":   {ir.TyUsize, []ir.Type{ir.TyI32, ir.TySliceMutU8, ir.TyU32}},
	"net::write":          {ir.TyUsize, []ir.Type{ir.TyI32, ir.TySliceU8}},
	"net::write_timeout":  {ir.TyUsize, []ir.Type{ir.TyI32, ir.TySliceU8, ir.TyU32}},
	"net::shutdown":       {ir.TyI32, []ir.Type{ir.TyI32, ir.TyI32}},
	"net::peer_addr":      {ir.TyUsize, []ir.Type{ir.TyI32, ir.TySliceMutU8}},
	"net::udp_bind":       {ir.TyI32, []ir.Type{ir.TyStr}},
	"net::udp_send_to":    {ir.TyUsize, []ir.Type{ir.TyI32, ir.TyStr, ir.TySliceU8}},
	"net::udp_recv_from":  {ir.TyUsize, []ir.Type{ir.TyI32, ir.TySliceMutU8, ir.TySliceMutU8, ir.TyU32}},
	"net::poll":           {ir.TyUsize, []ir.Type{ir.SliceOf(ir.TyI32, false), ir.SliceOf(ir.TyU16, false), ir.SliceOf(ir.TyU16, true), ir.TyU32}},
	"rand::fill":          {ir.TyUsize, []ir.Type{ir.TySliceMutU8}},
	"proc::run":           {ir.TyI32, []ir.Type{ir.TyStr, ir.SliceOf(ir.TyStr, false), ir.TySliceU8, ir.TySliceMutU8, ir.RefOf(ir.TyUsize, true), ir.TyI32}},
}

// NativeIOSignature exposes the same parameter and result spellings to the
// incremental checker without sharing mutable slices from the signature table.
func NativeIOSignature(scope, name string) ([]string, string, bool) {
	sig, ok := socketBuiltins[scope+"::"+name]
	if !ok {
		return nil, "", false
	}
	args := make([]string, len(sig.params))
	for i, t := range sig.params {
		args[i] = t.String()
	}
	return args, "!" + sig.result.String(), true
}
