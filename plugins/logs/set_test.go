package logs

import (
	"encoding/base64"
	"net/url"
	"testing"
)

// vectorSinkCase is one raw logs:set value with the error it should produce for an app.
type vectorSinkCase struct {
	name  string
	key   string
	value string
	err   string
}

const (
	errFileDir      = "Invalid vector sink, file sink path must be within /var/log/dokku/apps/myapp/"
	errFileClean    = "Invalid vector sink, file sink path must be in clean form, with no . or .. segments"
	errFileSegment  = "Invalid vector sink, file sink path may not have a segment that renders as empty, . or .."
	errFileStrftime = "Invalid vector sink, file sink path has an unsupported strftime specifier"
	errFileTemplate = "Invalid vector sink, file sink path may only use the dokku_app and dokku_cron_id template fields"
	errFileNoTmpl   = "Invalid vector sink, file sink path may not use template fields in vector-sink"
	errSocketMode   = "Invalid vector sink, socket sink mode must be tcp or udp"
	errStatsdMode   = "Invalid vector sink, statsd sink mode must be tcp or udp"
	errSocketPath   = "Invalid vector sink, socket sink path may not be set for an app"
	errStatsdPath   = "Invalid vector sink, statsd sink path may not be set for an app"
	errUnix         = "Invalid vector sink, unix socket addresses may not be used for an app"
	errKafka        = "Invalid vector sink, librdkafka_options may not be set for an app"
	errDollar       = "Invalid vector sink, option names may not contain $"
	errPgURL        = "Invalid vector sink, postgres endpoint must be a valid url"
	errPgHost       = "Invalid vector sink, postgres endpoint must name a network host"
	errPgQuery      = "Invalid vector sink, postgres endpoint query must be well formed"
	errPgSocket     = "Invalid vector sink, postgres endpoint host may not be a socket path"
)

// fileSink returns a raw file sink DSN for a path, encoded the way logs:set receives it
func fileSink(path string) string {
	return "file://?path=" + path
}

// b64 returns a base64enc: value, percent-encoded for a DSN
func b64(value string) string {
	return url.QueryEscape("base64enc:" + base64.StdEncoding.EncodeToString([]byte(value)))
}

func vectorSinkCases() []vectorSinkCase {
	dir := "/var/log/dokku/apps/myapp/"
	cron := "vector-cron-sink"
	plain := "vector-sink"
	return []vectorSinkCase{
		{name: "console", key: plain, value: "console://?encoding[codec]=json"},
		{name: "http", key: plain, value: "http://?uri=https%3A//loggerservice.com%3A1234/%3Ftoken%3Dabc1234%26type%3Dvector"},
		{name: "file in app dir", key: plain, value: fileSink(dir + "app.log")},
		{name: "file in app dir cron", key: cron, value: fileSink(dir + "cron.log")},
		{name: "cron id template", key: cron, value: fileSink(dir + "cron-{{ dokku_cron_id }}.log")},
		{name: "bare cron id template", key: cron, value: fileSink(dir + "{{ dokku_cron_id }}.log")},
		{name: "cron id template no spaces", key: cron, value: fileSink(dir + "{{dokku_cron_id}}.log")},
		{name: "cron id dot run", key: cron, value: fileSink(dir + "{{ dokku_cron_id }}...")},
		{name: "dokku_app template", key: cron, value: fileSink(dir + "{{ dokku_app }}-%25F.log")},
		{name: "strftime F", key: plain, value: fileSink(dir + "cron-%25F.log")},
		{name: "strftime Ymd", key: cron, value: fileSink(dir + "%25Y%25m%25d.log")},
		{name: "strftime pad flag", key: plain, value: fileSink(dir + "%25-d.log")},
		{name: "strftime 3f", key: plain, value: fileSink(dir + "%253f.log")},
		{name: "double dot in name", key: plain, value: fileSink(dir + "a..b.log")},
		{name: "cloudwatch template", key: plain, value: "aws_cloudwatch_logs://?group_name=g&stream_name={{ host }}&region=sa-east-1"},
		{name: "postgres network host", key: plain, value: "postgres://?endpoint=postgres%3A//user%3Apass@db%3A5432/logs&table=logs"},
		{name: "socket tcp", key: plain, value: "socket://?mode=tcp&address=example.com%3A9000&encoding[codec]=json"},
		{name: "statsd udp", key: plain, value: "statsd://?mode=udp&address=example.com%3A8125"},
		{name: "literal dollar value", key: plain, value: "http://?uri=https%3A//example.com/&auth[password]=pa$$word"},

		{name: "socket unix", key: plain, value: "socket://?mode=unix&path=/tmp/none.sock", err: errSocketMode},
		{name: "socket unix datagram", key: plain, value: "socket://?mode=unix_datagram&path=/tmp/none.sock", err: errSocketMode},
		{name: "socket no mode", key: plain, value: "socket://?address=example.com%3A9000", err: errSocketMode},
		{name: "socket table mode", key: plain, value: "socket://?mode[x]=tcp", err: errSocketMode},
		{name: "statsd unix", key: plain, value: "statsd://?mode=unix&path=/tmp/none.sock", err: errStatsdMode},
		{name: "socket path", key: plain, value: "socket://?mode=tcp&address=example.com%3A9000&path=/tmp/x", err: errSocketPath},
		{name: "statsd path", key: plain, value: "statsd://?mode=udp&path=/tmp/x", err: errStatsdPath},
		{name: "file outside", key: plain, value: fileSink("/tmp/x.log"), err: errFileDir},
		{name: "file other app", key: plain, value: fileSink("/var/log/dokku/apps/other/x.log"), err: errFileDir},
		{name: "file app prefix", key: plain, value: fileSink("/var/log/dokku/apps/myapp2/x.log"), err: errFileDir},
		{name: "file parent", key: plain, value: fileSink(dir + "../x.log"), err: errFileClean},
		{name: "file dot", key: plain, value: fileSink(dir + "./x.log"), err: errFileClean},
		{name: "cron id double dot", key: cron, value: fileSink(dir + "{{ dokku_cron_id }}.."), err: errFileSegment},
		{name: "cron id wrapped dots", key: cron, value: fileSink(dir + ".{{ dokku_cron_id }}."), err: errFileSegment},
		{name: "cron id single dot", key: cron, value: fileSink(dir + "{{ dokku_cron_id }}."), err: errFileSegment},
		{name: "cron id alone", key: cron, value: fileSink(dir + "{{ dokku_cron_id }}"), err: errFileSegment},
		{name: "cron id doubled", key: cron, value: fileSink(dir + "{{ dokku_cron_id }}{{ dokku_cron_id }}"), err: errFileSegment},
		{name: "stray brace", key: cron, value: fileSink(dir + "cron-{{ dokku_cron_id }}}}.log"), err: errFileTemplate},
		{name: "strftime dot f", key: plain, value: fileSink(dir + "%25.f.."), err: errFileStrftime},
		{name: "strftime dot f twice", key: plain, value: fileSink(dir + "%25.f.%25.f."), err: errFileStrftime},
		{name: "strftime dot 3f", key: plain, value: fileSink(dir + "%25.3f.."), err: errFileStrftime},
		{name: "strftime trailing", key: plain, value: fileSink(dir + "x%25"), err: errFileStrftime},
		{name: "strftime bang", key: plain, value: fileSink(dir + "%25!.log"), err: errFileStrftime},
		{name: "strftime J", key: plain, value: fileSink(dir + "%25J.log"), err: errFileStrftime},
		{name: "strftime padded F", key: plain, value: fileSink(dir + "%25-F.log"), err: errFileStrftime},
		{name: "strftime hash z", key: plain, value: fileSink(dir + "%25%23z.log"), err: errFileStrftime},
		{name: "postgres empty host", key: plain, value: "postgres://?endpoint=postgres:///db%3Fhost%3D/tmp", err: errPgHost},
		{name: "postgres socket host", key: plain, value: "postgres://?endpoint=postgres://db/x%3Fhost%3D/tmp", err: errPgSocket},
		{name: "postgres encoded host", key: plain, value: "postgres://?endpoint=postgres://%252Ftmp/db", err: errPgURL},
		{name: "postgres second host", key: plain, value: "postgres://?endpoint=postgres://db/x%3Fhost%3Ddb%26host%3D/tmp", err: errPgSocket},
		{name: "postgres semicolon", key: plain, value: "postgres://?endpoint=postgres://db/x%3Fhost%3D/tmp;x", err: errPgQuery},
		{name: "postgres bad escape", key: plain, value: "postgres://?endpoint=postgres://db/x%3Fhost%3D%25zz", err: errPgQuery},
		{name: "postgres no port host", key: plain, value: "postgres://?endpoint=postgres://:5432/db", err: errPgHost},
		{name: "postgres non string", key: plain, value: "postgres://?endpoint[x]=y", err: errPgURL},
		{name: "dollar key", key: plain, value: "kafka://?${X:-librdkafka_options}[a]=b", err: errDollar},
		{name: "dollar path key", key: plain, value: "socket://?mode=tcp&${X:-path}=/tmp/s", err: errDollar},
		{name: "nested dollar key", key: plain, value: "http://?request[headers][${X}]=y", err: errDollar},
		{name: "cron template in vector-sink", key: plain, value: fileSink(dir + "{{ dokku_cron_id }}.log"), err: errFileNoTmpl},
		{name: "app template in vector-sink", key: plain, value: fileSink(dir + "{{ dokku_app }}.log"), err: errFileNoTmpl},
		{name: "message template", key: cron, value: fileSink(dir + "{{ message }}.log"), err: errFileTemplate},
		{name: "message template plain", key: plain, value: fileSink(dir + "{{ message }}.log"), err: errFileNoTmpl},
		{name: "path array", key: plain, value: "file://?path[]=" + dir + "x.log", err: errFileDir},
		{name: "redis unix", key: plain, value: "redis://?endpoint=unix:///x", err: errUnix},
		{name: "redis space unix", key: plain, value: "redis://?endpoint=%20unix:///x", err: errUnix},
		{name: "redis tab unix", key: plain, value: "redis://?endpoint=un%09ix:///x", err: errUnix},
		{name: "redis plus unix", key: plain, value: "redis://?endpoint=redis%2Bunix:///x", err: errUnix},
		{name: "nested base64 unix", key: plain, value: "http://?request[headers][x]=" + b64("unix:///x"), err: errUnix},
		{name: "base64 file outside", key: plain, value: "file://?path=" + b64("/tmp/x.log"), err: errFileDir},
		{name: "kafka options", key: plain, value: "kafka://?librdkafka_options[plugin.library.paths]=x", err: errKafka},
	}
}

func TestValidateVectorSinkForApp(t *testing.T) {
	for _, tc := range vectorSinkCases() {
		t.Run(tc.name, func(t *testing.T) {
			err := validateVectorSink("myapp", tc.key, tc.value)
			if tc.err == "" {
				if err != nil {
					t.Fatalf("validateVectorSink(%q) error = %v, want nil", tc.value, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("validateVectorSink(%q) = nil, want %q", tc.value, tc.err)
			}
			if err.Error() != tc.err {
				t.Fatalf("validateVectorSink(%q) error = %q, want %q", tc.value, err.Error(), tc.err)
			}
		})
	}
}

func TestValidateVectorSinkForGlobal(t *testing.T) {
	for _, tc := range vectorSinkCases() {
		if tc.err == "" {
			continue
		}
		t.Run(tc.name, func(t *testing.T) {
			if err := validateVectorSink("--global", tc.key, tc.value); err != nil {
				t.Fatalf("validateVectorSink(--global, %q) error = %v, want nil", tc.value, err)
			}
		})
	}
}
