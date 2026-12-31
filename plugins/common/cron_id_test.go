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

func TestPropertyCloneUpdatesCronIDs(t *testing.T) {
	setupPropertyMapTest(t)
	otherID := EncodeCronID("other", "node index.js", "@daily")
	longCommand := strings.Repeat("x", 200)

	for property, value := range map[string]string{
		cronID68 + ".limit.cpu":       "1",
		"labels." + cronID68 + ".pod": "2",
		"maintenance." + cronID68:     "3",
		"maintenance." + otherID:      "4",
		"web.limit.cpu":               "5",
		"maintenance." + EncodeCronID("node-js-app", longCommand, "@daily"): "6",
	} {
		Expect(PropertyWrite(propertyTestPlugin, "node-js-app", property, value)).To(Succeed())
	}
	Expect(PropertyClone(propertyTestPlugin, "node-js-app", "web-2")).To(Succeed())

	newID := EncodeCronID("web-2", "npm run send-email", "0 0 * * *")
	cloned, err := PropertyGetAll(propertyTestPlugin, "web-2")
	Expect(err).NotTo(HaveOccurred())
	Expect(cloned).To(Equal(map[string]string{
		newID + ".limit.cpu":       "1",
		"labels." + newID + ".pod": "2",
		"maintenance." + newID:     "3",
		"maintenance." + otherID:   "4",
		"web.limit.cpu":            "5",
		"maintenance." + EncodeCronID("web-2", longCommand, "@daily"): "6",
	}))
}
