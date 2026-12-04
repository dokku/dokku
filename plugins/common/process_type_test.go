package common

import (
	"strings"
	"testing"

	. "github.com/onsi/gomega"
)

func TestValidateProcessType(t *testing.T) {
	RegisterTestingT(t)

	for _, processType := range []string{"web", "Worker", "urgent-worker", "urgent_worker", "worker2", "_worker", strings.Repeat("a", 63)} {
		Expect(ValidateProcessType(processType)).To(Succeed(), processType)
	}

	for _, processType := range []string{"", " ", "worker.one", "worker one", "worker/one", "worker\n", strings.Repeat("a", 64)} {
		Expect(ValidateProcessType(processType)).To(HaveOccurred(), processType)
	}
}
