{{- define "print.annotations" }}
{{- if and .config.annotations (hasKey .config.annotations .key) }}
{{- $annotations := get .config.annotations .key }}
{{- range $k, $v := $annotations }}
{{ $k }}: {{ $v | quote }}
{{- end }}
{{- end }}
{{- end }}

{{- define "print.labels" }}
{{- if and .config.labels (hasKey .config.labels .key) }}
{{- $labels := get .config.labels .key }}
{{- range $k, $v := $labels }}
{{ $k }}: {{ $v | quote }}
{{- end }}
{{- end }}
{{- end }}

{{/*
dokku.systemChart.appVersionAtLeast prints "true" when the named system chart's app version is at
least the given version, and nothing otherwise. A chart that is not installed, or whose app version
is unknown, counts as the newest version, so templates render for the pinned charts by default.
Pass a constraint version with a -0 suffix so that prerelease app versions also match.
Usage: include "dokku.systemChart.appVersionAtLeast" (dict "root" $ "release" "traefik" "version" "3.0.0-0")
*/}}
{{- define "dokku.systemChart.appVersionAtLeast" -}}
{{- $global := .root.Values.global | default dict -}}
{{- $charts := $global.system_charts | default dict -}}
{{- $chart := get $charts .release -}}
{{- $appVersion := "" -}}
{{- if kindIs "map" $chart -}}
{{- if $chart.installed -}}
{{- $appVersion = toString ($chart.app_version | default "") -}}
{{- end -}}
{{- end -}}
{{- if or (eq $appVersion "") (semverCompare (printf ">=%s" .version) $appVersion) -}}
true
{{- end -}}
{{- end -}}

{{/*
dokku.traefik.apiVersion prints the API version for Traefik CRDs. Traefik 2.10 moved its CRDs from
traefik.containo.us to traefik.io, and upgraded clusters keep serving the old group alongside the
new one, so the old group is only used when it is the only one served.
*/}}
{{- define "dokku.traefik.apiVersion" -}}
{{- if and (not (.Capabilities.APIVersions.Has "traefik.io/v1alpha1")) (.Capabilities.APIVersions.Has "traefik.containo.us/v1alpha1") -}}
traefik.containo.us/v1alpha1
{{- else -}}
traefik.io/v1alpha1
{{- end -}}
{{- end -}}

{{/*
traefik.host.match renders a domain as a Traefik router rule. A wildcard label matches a single
label, mirroring both DNS and Kubernetes Ingress wildcard hosts. Traefik v2 resolves HostRegexp
through gorilla/mux, where the pattern is a {name:regexp} template and every literal segment is
quoted, so the wildcard label is spelled out as a named group. Traefik v3 reads HostRegexp as a
plain Go regular expression, so the rest of the domain is escaped instead. A cluster that only
serves the traefik.containo.us CRDs runs Traefik v2, even when no traefik release is installed.
Usage: include "traefik.host.match" (dict "root" $ "domain" $domain.name)
*/}}
{{- define "traefik.host.match" -}}
{{- if hasPrefix "*." .domain -}}
{{- $v2Only := and (not (.root.Capabilities.APIVersions.Has "traefik.io/v1alpha1")) (.root.Capabilities.APIVersions.Has "traefik.containo.us/v1alpha1") -}}
{{- if and (not $v2Only) (include "dokku.systemChart.appVersionAtLeast" (dict "root" .root "release" "traefik" "version" "3.0.0-0")) -}}
HostRegexp(`^[^.]+\.{{ trimPrefix "*." .domain | regexQuoteMeta }}$`)
{{- else -}}
HostRegexp(`{subdomain:[^.]+}.{{ trimPrefix "*." .domain }}`)
{{- end -}}
{{- else -}}
Host(`{{ .domain }}`)
{{- end -}}
{{- end -}}

{{- define "primary.port" -}}
{{- $found := dict -}}
{{- range $idx, $port_map := . -}}
{{- if hasPrefix "https-443-" $port_map.name -}}
{{- $found := set $found "https-443" $port_map.name -}}
{{- end -}}
{{- if hasPrefix "http-80-" $port_map.name -}}
{{- $found := set $found "http-80" $port_map.name -}}
{{- end -}}
{{- if and (eq "https" $port_map.scheme) (not (hasKey $found "https")) -}}
{{- $found := set $found "https" $port_map.name -}}
{{- end -}}
{{- if and (eq "http" $port_map.scheme) (not (hasKey $found "http")) -}}
{{- $found := set $found "http" $port_map.name -}}
{{- end -}}
{{- if not (hasKey $found "any") -}}
{{- $found := set $found "any" $port_map.name -}}
{{- end -}}
{{- end -}}
{{- if hasKey $found "https-443" -}}
{{- get $found "https-443" -}}
{{- else if hasKey $found "http-80" -}}
{{- get $found "http-80" -}}
{{- else if hasKey $found "https" -}}
{{- get $found "https" -}}
{{- else if hasKey $found "http" -}}
{{- get $found "http" -}}
{{- else if hasKey $found "any" -}}
{{- get $found "any" -}}
{{- end -}}
{{- end -}}

{{/*
dokku.gateway.routeToKeda prints "true" when requests to a process go through the keda http
interceptor, and nothing otherwise.
Usage: include "dokku.gateway.routeToKeda" (dict "root" $ "config" $config)
*/}}
{{- define "dokku.gateway.routeToKeda" -}}
{{- $autoscaling := .config.autoscaling | default dict -}}
{{- $trigger := $autoscaling.http_trigger | default dict -}}
{{- if and $autoscaling.enabled (eq (toString $autoscaling.type) "keda") (eq (toString $trigger.type) "http") (.root.Capabilities.APIVersions.Has "http.keda.sh/v1alpha1") -}}
true
{{- end -}}
{{- end -}}

{{/*
dokku.gateway.routeMetadata prints the metadata of an HTTPRoute.
Usage: include "dokku.gateway.routeMetadata" (dict "root" $ "config" $config "processName" $processName "name" $name "method" $method)
*/}}
{{- define "dokku.gateway.routeMetadata" -}}
{{- $global := .root.Values.global -}}
annotations:
  {{ include "print.annotations" (dict "config" $global "key" "httproute") | indent 2 }}
  {{ include "print.annotations" (dict "config" .config "key" "httproute") | indent 2 }}
  dokku.com/managed: "true"
  dokku.com/ingress-method: {{ .method | quote }}
labels:
  {{ include "print.labels" (dict "config" $global "key" "httproute") | indent 2 }}
  {{ include "print.labels" (dict "config" .config "key" "httproute") | indent 2 }}
  app.kubernetes.io/instance: {{ printf "%s-%s" $global.app_name .processName | quote }}
  app.kubernetes.io/name: {{ .processName | quote }}
  app.kubernetes.io/part-of: {{ $global.app_name | quote }}
name: {{ .name | quote }}
namespace: {{ $global.namespace | quote }}
{{- end -}}

{{/*
dokku.gateway.parentRef prints the list entry that attaches an HTTPRoute to a single listener.
Usage: include "dokku.gateway.parentRef" (dict "listenerSet" $listenerSet "listener" $listener)
*/}}
{{- define "dokku.gateway.parentRef" -}}
- group: gateway.networking.k8s.io
  kind: ListenerSet
  name: {{ .listenerSet | quote }}
  sectionName: {{ .listener | quote }}
{{- end -}}
