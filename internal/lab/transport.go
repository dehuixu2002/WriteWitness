// Package lab runs a controlled, Unix-only MCP experiment. The private file
// descriptors carry target observations and test truth on separate pipes.
package lab

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"time"

	"github.com/dehuixu2002/WriteWitness/internal/verify"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const revision = "2026-07-28"

func implementation(name string) *mcp.Implementation {
	return &mcp.Implementation{Name: name, Version: "0.1.0"}
}

// Connect only to a copy of this executable. Never inherit provider keys.
func connect(ctx context.Context, role, mode, tool string, files ...*os.File) (*mcp.ClientSession, error) {
	return connectProfile(ctx, role, mode, []string{tool}, files...)
}

func connectProfile(ctx context.Context, role, mode string, expected []string, files ...*os.File) (*mcp.ClientSession, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, exe, role, mode)
	cmd.Env = []string{"WW_CHILD=1", "GORACE=atexit_sleep_ms=0"}
	cmd.Stderr = os.Stderr
	cmd.ExtraFiles = files
	transport := &mcp.CommandTransport{Command: cmd, TerminateDuration: time.Second, MaxLineLength: verify.MaxBytes}
	client := mcp.NewClient(implementation("ww-runner"), nil)
	session, err := client.Connect(ctx, transport, &mcp.ClientSessionOptions{ProtocolVersion: revision})
	if err != nil {
		return nil, err
	}
	tools, err := session.ListTools(ctx, nil)
	var names []string
	if err == nil && tools != nil && tools.NextCursor == "" {
		for _, t := range tools.Tools {
			names = append(names, t.Name)
		}
		slices.Sort(names)
	}
	if err != nil || !slices.Equal(names, expected) || session.InitializeResult().ProtocolVersion != revision {
		session.Close()
		return nil, errors.New("unexpected MCP protocol or tool list")
	}
	return session, nil
}

// Child handles only invocations from the synthetic supervisor.
func Child(ctx context.Context, role, mode string) error {
	if os.Getenv("WW_CHILD") != "1" {
		return errors.New("internal role")
	}
	if role == "_proposals" || role == "_dbfixture" {
		file := os.NewFile(3, "lab-enrollment")
		if file == nil {
			return errors.New("missing enrollment descriptor")
		}
		defer file.Close()
		if role == "_dbfixture" {
			return serveDBFixture(ctx, mode, file)
		}
		return serveProposals(ctx, file)
	}
	truth := os.NewFile(3, "lab-grader")
	if truth == nil {
		return errors.New("missing grader pipe")
	}
	defer truth.Close()
	switch role {
	case "_gateway":
		return gateway(ctx, mode, truth)
	case "_fixture":
		view := os.NewFile(4, "lab-observer")
		if view == nil {
			return errors.New("missing observation pipe")
		}
		defer view.Close()
		return fixture(ctx, mode, truth, view)
	}
	return errors.New("unknown role")
}
