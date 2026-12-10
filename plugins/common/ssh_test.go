package common

import (
	"context"
	"errors"
	"fmt"
	"testing"

	. "github.com/onsi/gomega"
	"golang.org/x/crypto/ssh"
)

type fakeSshExitError struct {
	status int
}

func (e *fakeSshExitError) Error() string {
	return fmt.Sprintf("process exited with status %d", e.status)
}

func (e *fakeSshExitError) ExitStatus() int {
	return e.status
}

func TestSshExitCode(t *testing.T) {
	RegisterTestingT(t)

	t.Run("success", func(t *testing.T) {
		RegisterTestingT(t)
		code, err := sshExitCode(nil, nil)
		Expect(err).NotTo(HaveOccurred())
		Expect(code).To(Equal(0))
	})

	t.Run("remote exit status", func(t *testing.T) {
		RegisterTestingT(t)
		code, err := sshExitCode(&fakeSshExitError{status: 3}, nil)
		Expect(err).NotTo(HaveOccurred())
		Expect(code).To(Equal(3))
	})

	t.Run("wrapped remote exit status", func(t *testing.T) {
		RegisterTestingT(t)
		code, err := sshExitCode(fmt.Errorf("wrapped: %w", &fakeSshExitError{status: 7}), nil)
		Expect(err).NotTo(HaveOccurred())
		Expect(code).To(Equal(7))
	})

	t.Run("missing exit status", func(t *testing.T) {
		RegisterTestingT(t)
		code, err := sshExitCode(&ssh.ExitMissingError{}, nil)
		Expect(err).NotTo(HaveOccurred())
		Expect(code).To(Equal(255))
	})

	t.Run("other error", func(t *testing.T) {
		RegisterTestingT(t)
		transportErr := errors.New("connection reset")
		code, err := sshExitCode(transportErr, nil)
		Expect(err).To(MatchError(transportErr))
		Expect(code).To(Equal(0))
	})

	t.Run("context done with other error", func(t *testing.T) {
		RegisterTestingT(t)
		code, err := sshExitCode(errors.New("connection reset"), context.Canceled)
		Expect(err).To(MatchError(context.Canceled))
		Expect(code).To(Equal(0))
	})

	t.Run("context done with exit status", func(t *testing.T) {
		RegisterTestingT(t)
		code, err := sshExitCode(&fakeSshExitError{status: 130}, context.DeadlineExceeded)
		Expect(err).To(MatchError(context.DeadlineExceeded))
		Expect(code).To(Equal(130))
	})
}
