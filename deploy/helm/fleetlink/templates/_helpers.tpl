{{- define "fleetlink.labels" -}}
app.kubernetes.io/part-of: fleetlink
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end -}}

{{- define "fleetlink.podSecurity" -}}
runAsNonRoot: true
seccompProfile: { type: RuntimeDefault }
{{- end -}}

{{- define "fleetlink.containerSecurity" -}}
allowPrivilegeEscalation: false
readOnlyRootFilesystem: true
capabilities: { drop: ["ALL"] }
{{- end -}}
