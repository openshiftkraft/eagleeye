{{- define "eagleeye.tag" -}}
{{- .Values.image.tag | default .Values.source.ref | replace "/" "-" | trunc 63 -}}
{{- end -}}

{{- define "eagleeye.image" -}}
image-registry.openshift-image-registry.svc:5000/{{ .root.Values.namespaces.console }}/{{ .name }}:{{ include "eagleeye.tag" .root }}
{{- end -}}

{{- define "eagleeye.gitlabUrl" -}}
{{- .Values.gitlab.url | default (printf "https://gitlab-gitlab.%s" .Values.deployer.domain) -}}
{{- end -}}
