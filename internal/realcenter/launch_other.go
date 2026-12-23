//go:build !windows

package realcenter

import "os/exec"

func startApplication(executable, workingDir string) (int, func(), error) {
	cmd := exec.Command(executable)
	cmd.Dir = workingDir
	if err := cmd.Start(); err != nil {
		return 0, nil, err
	}
	pid := cmd.Process.Pid
	return pid, func() { _ = cmd.Wait() }, nil
}
