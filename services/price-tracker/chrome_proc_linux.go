//go:build linux

package pricetracker

import (
	"os"
	"os/exec"
	"syscall"

	"github.com/chromedp/chromedp"
)

// chromeNobody is the unprivileged uid/gid Chromium runs as when the bot is root.
const chromeNobody = 65534

// chromeProcessOptions are process settings (not browser flags): a minimal
// environment (no bot tokens), HOME/TMPDIR/cwd in the run's temp dir, Pdeathsig
// SIGKILL and, when the bot is root, an unprivileged uid/gid with the temp dir
// chowned to it.
func chromeProcessOptions(dir string) []chromedp.ExecAllocatorOption {
	root := os.Geteuid() == 0
	if root {
		_ = os.Chown(dir, chromeNobody, chromeNobody)
	}
	return []chromedp.ExecAllocatorOption{
		chromedp.NoInheritEnv,
		chromedp.Env("PATH=/usr/local/bin:/usr/bin:/bin", "HOME="+dir, "TMPDIR="+dir, "LANG=C.UTF-8"),
		chromedp.ModifyCmdFunc(func(cmd *exec.Cmd) {
			cmd.Dir = dir
			if cmd.SysProcAttr == nil {
				cmd.SysProcAttr = new(syscall.SysProcAttr)
			}
			cmd.SysProcAttr.Pdeathsig = syscall.SIGKILL
			if root {
				cmd.SysProcAttr.Credential = &syscall.Credential{Uid: chromeNobody, Gid: chromeNobody}
			}
		}),
	}
}
