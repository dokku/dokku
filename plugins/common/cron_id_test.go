package common

import (
	"strings"
	"testing"

	. "github.com/onsi/gomega"
)

const (
	cronID56 = "5fie4j8nqejlgrwuldlylg0642xx67brzc50b8mss9letexuz6wibwqh"
	cronID68 = "l54soc7stvha2vp86uiw4a623g3onru9lb7ys3vaxryd4kckz9uo0034tb0hgnai45re"
)

func TestCronIDsRoundTrip(t *testing.T) {
	RegisterTestingT(t)

	Expect(EncodeCronID("node-js-app", "node index.js", "@daily")).To(Equal(cronID56))
	Expect(EncodeCronID("node-js-app", "npm run send-email", "0 0 * * *")).To(Equal(cronID68))

	for _, command := range []string{"node index.js", "npm run send-email", "echo a===b", "echo a=", "echo ünï", strings.Repeat("x", 500)} {
		appName, decoded, schedule, ok := DecodeCronID(EncodeCronID("node-js-app", command, "0 0 * * *"))
		Expect(ok).To(BeTrue(), command)
		Expect(appName).To(Equal("node-js-app"))
		Expect(decoded).To(Equal(command))
		Expect(schedule).To(Equal("0 0 * * *"))
	}
}

func TestDecodeCronIDRefusesOtherValues(t *testing.T) {
	RegisterTestingT(t)

	for _, value := range []string{"web", "cron", "_default_", "", strings.Repeat("a", 64), strings.ToUpper(cronID68), "0" + cronID68, "+" + cronID68, cronID68 + "-", EncodeCronID("node-js-app", "", "@daily")} {
		_, _, _, ok := DecodeCronID(value)
		Expect(ok).To(BeFalse(), value)
	}
}
