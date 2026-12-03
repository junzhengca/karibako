package main

import (
	"context"
	"io"
	"os"
	"os/exec"
	"time"

	"golang.org/x/sys/windows/svc"
)

type prepareService struct{}

func (prepareService) Execute(_ []string, cmds <-chan svc.ChangeRequest, statuses chan<- svc.Status) (bool, uint32) {
	status := svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	statuses <- status
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", `C:\KaribakoPrep\prepare.ps1`)
		console, err := os.OpenFile(`\\.\COM1`, os.O_WRONLY, 0)
		out := io.Writer(io.Discard)
		if err == nil {
			defer console.Close()
			out = console
		}
		cmd.Stdout, cmd.Stderr = out, out
		result <- cmd.Run()
	}()
	for {
		select {
		case req := <-cmds:
			switch req.Cmd {
			case svc.Interrogate:
				statuses <- status
			case svc.Stop, svc.Shutdown:
				return false, 0
			}
		case err := <-result:
			if err != nil {
				return false, 1
			}
			return false, 0
		}
	}
}

func main() {
	_ = svc.Run("KaribakoBetaPrep", prepareService{})
}
