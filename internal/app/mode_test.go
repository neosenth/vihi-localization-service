package app

import "testing"

func TestResolveMode(t *testing.T) {
	tests := []struct {
		name       string
		target     string
		want       Mode
		wantErr    bool
		runsServer bool
		runsWorker bool
	}{
		{name: "unset defaults to all", target: "", want: ModeAll, runsServer: true, runsWorker: true},
		{name: "whitespace defaults to all", target: "  ", want: ModeAll, runsServer: true, runsWorker: true},
		{name: "explicit all", target: "all", want: ModeAll, runsServer: true, runsWorker: true},
		{name: "all is case-insensitive", target: "ALL", want: ModeAll, runsServer: true, runsWorker: true},
		{name: "server only", target: "server", want: ModeServer, runsServer: true, runsWorker: false},
		{name: "legacy server alias", target: "localization-server", want: ModeServer, runsServer: true, runsWorker: false},
		{name: "worker only", target: "worker", want: ModeWorker, runsServer: false, runsWorker: true},
		{name: "legacy worker alias", target: "localization-worker", want: ModeWorker, runsServer: false, runsWorker: true},
		{name: "worker with surrounding whitespace", target: " worker ", want: ModeWorker, runsServer: false, runsWorker: true},
		{name: "unknown value errors", target: "bogus", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ResolveMode(tt.target)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("ResolveMode(%q) = %q, want error", tt.target, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("ResolveMode(%q) unexpected error: %v", tt.target, err)
			}
			if got != tt.want {
				t.Fatalf("ResolveMode(%q) = %q, want %q", tt.target, got, tt.want)
			}
			if got.RunsServer() != tt.runsServer {
				t.Errorf("Mode(%q).RunsServer() = %v, want %v", got, got.RunsServer(), tt.runsServer)
			}
			if got.RunsWorker() != tt.runsWorker {
				t.Errorf("Mode(%q).RunsWorker() = %v, want %v", got, got.RunsWorker(), tt.runsWorker)
			}
		})
	}
}
