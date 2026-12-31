package dockeroptions

import (
	"testing"

	. "github.com/onsi/gomega"
)

var refusedHostAccessOptions = []string{
	"--privileged",
	"--privileged=true",
	"--use-api-socket",
	"--cap-add SYS_ADMIN",
	"--cap-add=SYS_ADMIN",
	"--device /dev/sda",
	"--device=/dev/sda",
	"--device-cgroup-rule 'c 8:* rwm'",
	"--device-read-bps /dev/sda:1mb",
	"--env-file /x",
	"--env-file=/x",
	"--label-file /x",
	"--cidfile /x",
	"--mount type=bind,src=/,dst=/h",
	"--mount=type=bind,src=/,dst=/h",
	"--volumes-from x",
	"--volume-driver x",
	"--runtime x",
	"--cgroup-parent x",
	"--secret id=a,src=/x",
	"--secret=id=a,src=/x",
	"--ssh default",
	"--allow network.host",
	"--trust-builder",
	"--trust-extra-buildpacks",
	"--lifecycle-image x",
	"--userns-host",
	"--docker-host tcp://127.0.0.1:2375",
	"--docker-host=unix:///run/x.sock",
	"--docker-tls-verify 1",
	"--docker-tls-verify=true",
	"--builder remote",
	"--builder=remote",
	"'--builder' remote",
	"-v /:/h",
	"-v=/:/h",
	"-v/:/h",
	"-tv/:/h",
	"-itv /:/h",
	"--volume /:/h",
	"--volume=/:/h",
	"--volume myvol:/d",
	"--network host",
	"--network=host",
	"--net=container:x",
	"--network name=host",
	"--network name=HOST",
	"--network 'name= host'",
	`--network '"name=host"'`,
	"--net=name=container:x,alias=a",
	"--ipc host",
	"--pid container:x",
	"--uts host",
	"--userns host",
	"--cgroupns host",
	"--security-opt seccomp=unconfined",
	"--cache-to type=local,dest=/x",
	"--cache-to TYPE=Local,dest=/x",
	`--cache-to '"type=local",dest=/x'`,
	`--cache-to 'type="local'`,
	"--cache-from type=local,src=/x",
	"--cache-from type=s3,region=us-east-1,bucket=x",
	"--cache-to TYPE=S3,bucket=x",
	"--cache-to type=gha",
	"--cache-from=type=azblob,name=x",
	"--cache-from type=registry,ref=x,type=s3",
	"--cache-from type=unknown",
	"--cache-from 'type=s3,bucket=x, type=registry'",
	"--cache-from 'type=s3,bucket=x,type =registry'",
	"--cache-from 'type=s3,bucket=x,type= registry'",
	"--cache-to 'type=local,dest=/x, type=inline'",
	"--cache-to 'type=local,dest=/x,\ttype=inline'",
	"--network 'name=bridge, name=host'",
	"--cache-from 'type=registry,ref=x, type=s3'",
	"--cache 'type=build;format=bind;source=/x'",
	`--cache '"type=build;format=bind;source=/x"'`,
	"--cache 'type=build;format=volume;name=cache-other'",
	"--cache 'type=build;format=volume;source=cache-other'",
	"--cache 'type=build;format=bind;source=/x; format=volume'",
	"--cache 'type=build;format=bind;source=/x;format =image'",
	"--cache 'type=build;name=cache-other'",
	"--cache 'type=launch;format=image;name=cache-other'",
	"--cache 'type=build;format=image;name=registry/cache'",
	"--cache 'type=build;format=volume'",
	"--cache='type=build;format=image;name=registry/cache'",
	"--buildpack /x",
	"--buildpack ~/x",
	"--pre-buildpack /x",
	"--post-buildpack=../x",
	"-b ../x",
	"-b=/x",
	"--extension file:///x",
	"--buildpack heroku/nodejs,/x",
	"-b heroku/nodejs,../x",
	"--extension a/b,file:///x",
	`--buildpack '"/x"'`,
	"--buildpack a/%2e%2e/%2E%2E/x",
	"-b a%2F..%2Fx",
	"--extension a/b,%2Fx",
	"--pre-buildpack %7E/x",
	"--post-buildpack file%3A///x",
	"--buildpack a%/%2e%2e/x",
	"-b %2Fx/%zz",
	"-b '%2Fx/build +%s'",
	"--extension a%2F..%2Fx%",
	"--pre-buildpack %7E/x%2",
	"--post-buildpack file%3A///x%",
	"--buildpack a/b%,%2Fx",
	"--network",
	"--security-opt",
	"--volume",
}

var allowedHostAccessOptions = []string{
	"--network bridge",
	"--network name=mynet",
	"--security-opt no-new-privileges",
	"--security-opt no-new-privileges:true",
	"--security-opt no-new-privileges=true",
	"--cache-from type=registry,ref=x",
	"--cache-from ref=x",
	"--cache-from user/app:cache",
	"--cache-from type=s3,type=registry,ref=x",
	"--cache-to TYPE=Registry,ref=x",
	"--cache-to type=inline",
	"--cache-image registry/cache",
	"--buildpack heroku/nodejs",
	"--buildpack heroku/nodejs,heroku/python",
	"--pre-buildpack a/b,c",
	"--buildpack https://e.com/a%2Cb.tgz",
	"--pre-buildpack https://e.com/a%2Cb.tgz",
	"--buildpack heroku/nodejs%",
	"-b 'npm run build'",
	"-b 'date +%s'",
	`-b "printf '%s' x"`,
	"-b 'make V=%'",
	"-b 'make V=%%2e%2e/x'",
	"-v /data",
	"--memory 1g",
	"-e A=b",
	"--gpus all",
	"--restart=on-failure:10",
	"--add-host foo:127.0.0.1",
	"--network-alias web",
}

func TestValidateOptionHostAccessNonRoot(t *testing.T) {
	RegisterTestingT(t)
	t.Setenv("SSH_USER", "dokku")

	for _, option := range refusedHostAccessOptions {
		err := validateOptionHostAccess(option)
		Expect(err).To(HaveOccurred(), option)
		Expect(err.Error()).To(ContainSubstring("can only be added as root on the Dokku server"), option)
	}

	for _, option := range allowedHostAccessOptions {
		Expect(validateOptionHostAccess(option)).To(Succeed(), option)
	}
}

func TestValidateOptionHostAccessRoot(t *testing.T) {
	RegisterTestingT(t)
	t.Setenv("SSH_USER", "root")

	for _, option := range append(refusedHostAccessOptions, allowedHostAccessOptions...) {
		Expect(validateOptionHostAccess(option)).To(Succeed(), option)
	}
}

func TestValidateOptionHostAccessErrorNamesOption(t *testing.T) {
	RegisterTestingT(t)
	t.Setenv("SSH_USER", "dokku")

	err := validateOptionHostAccess("-tv/:/h")
	Expect(err).To(MatchError("The --volume option can only be added as root on the Dokku server"))

	err = validateOptionHostAccess("--privileged")
	Expect(err).To(MatchError("The --privileged option can only be added as root on the Dokku server"))
}
