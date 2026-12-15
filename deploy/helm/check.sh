#!/usr/bin/env sh
# Checks the chart: lints it, renders it with each values file in ci/ (and the
# Flux override), validates the manifests with kubeconform when it is on PATH,
# and runs `humagenctl config check` on the humagen.yaml each render puts in its
# ConfigMap, so the chart cannot render a spec humagen refuses.
#
#   deploy/helm/check.sh            # from the repository root; make chart-check
#
# HELM, KUBECONFORM and HUMAGEN override the commands used.
set -eu

root=$(cd "$(dirname "$0")/../.." && pwd)
chart="$root/deploy/helm/humagen"
helm=${HELM:-helm}
kubeconform=${KUBECONFORM:-kubeconform}
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

if [ -n "${HUMAGEN:-}" ]; then
	humagen=$HUMAGEN
else
	(cd "$root" && go build -o "$work/humagen" ./cmd/humagenctl)
	humagen="$work/humagen"
fi

"$helm" lint --strict "$chart" -f "$chart/ci/default-values.yaml"

# The scheduled job's subcommand must exist in the release binary and refuse
# to start without an explicit tenant, customer and reader.
"$humagen" help | grep -F 'humagenctl authz'
if "$humagen" authz sync-google-directory >"$work/directory-usage" 2>&1; then
	echo "directory sync accepted an empty configuration" >&2
	exit 1
fi
grep -F 'usage: humagenctl authz sync-google-directory -tenant' "$work/directory-usage"

for values in "$chart"/ci/*.yaml "$root/deploy/flux/app/values.yaml" "$root/deploy/kind/values.yaml"; do
	name=$(basename "$(dirname "$values")")-$(basename "$values" .yaml)
	out="$work/$name.yaml"
	"$helm" lint --strict "$chart" -f "$values" >/dev/null
	"$helm" template humagen "$chart" -f "$values" >"$out"
	if command -v "$kubeconform" >/dev/null 2>&1; then
		# KEDA's ScaledObject and TriggerAuthentication are CRDs kubeconform
		# has no schema for.
		"$kubeconform" -strict -summary -skip ScaledObject,TriggerAuthentication "$out"
	else
		echo "kubeconform not found: skipping schema checks for $name"
	fi
	# The ConfigMap's humagen.yaml, as the pod would read it.
	python3 -I - "$out" "$work/$name.humagen.yaml" <<'EOF'
import sys, yaml
for doc in yaml.safe_load_all(open(sys.argv[1])):
    if doc and doc.get("kind") == "ConfigMap" and "humagen.yaml" in doc.get("data", {}):
        open(sys.argv[2], "w").write(doc["data"]["humagen.yaml"])
        break
else:
    sys.exit("no ConfigMap with humagen.yaml in " + sys.argv[1])
EOF
	"$humagen" config check -f "$work/$name.humagen.yaml"
done

# What the chart must refuse.
refuse() {
	if "$helm" template humagen "$chart" -f "$chart/ci/default-values.yaml" "$@" >/dev/null 2>&1; then
		echo "rendered, but should have refused: $*"
		exit 1
	fi
}
refuse --set system.spec.auth.kind=dev
# The kubernetes sandbox needs a namespace of its own and a quota, its capacity.
refuse -f "$chart/ci/kubernetes-sandbox-values.yaml" --namespace sandboxes --set system.spec.sandbox.kubernetes.namespace=sandboxes
refuse -f "$chart/ci/kubernetes-sandbox-values.yaml" --set kubernetesSandbox.quota=null
# tailscale trusts headers from the pod's loopback: only with the Tailscale
# proxy container in the pod (ci/tailscale-values.yaml), never behind an
# Ingress, never under development.loopback, and the proxy only for tailscale.
refuse --set system.spec.auth.kind=tailscale
refuse -f "$chart/ci/tailscale-values.yaml" --set development.tailscaleSignIn=false
refuse -f "$chart/ci/tailscale-values.yaml" --set-string development.tailscaleSignIn=false
refuse -f "$chart/ci/tailscale-values.yaml" --set ingress.enabled=true
refuse -f "$chart/ci/tailscale-values.yaml" --set development.loopback=true
refuse --set system.spec.auth.kind=iap --set system.spec.auth.oidc=null
# development.loopback lets dev sign-in through only on the pod's loopback,
# never tailscale (no proxy in development), and never behind an Ingress.
refuse -f "$root/deploy/kind/values.yaml" --set system.spec.auth.kind=tailscale
refuse -f "$root/deploy/kind/values.yaml" --set ingress.enabled=true
# The grace period must cover the preStop sleep, the drain and the HTTP
# shutdown, and the durations must parse.
refuse --set terminationGracePeriodSeconds=40
refuse --set shutdown.drainGrace=2m
refuse --set shutdown.drainGrace=25
refuse --set shutdown.httpTimeout=500ms
# The server's autoscaler stays at one replica while the stores are
# single-writer.
refuse --set autoscaling.enabled=true --set autoscaling.maxReplicas=2
refuse --set autoscaling.enabled=true --set autoscaling.minReplicas=2
# More than one replica needs a bus the replicas share: never the in-memory
# bus, on memory stores or declared over Postgres stores.
refuse -f "$chart/ci/scale-values.yaml" --set system.spec.bus.kind=memory
refuse -f "$chart/ci/scale-values.yaml" --set autoscaling.enabled=false --set replicaCount=2 --set system.spec.bus.kind=memory
refuse --set replicaCount=2 --set system.spec.stores.kind=memory --set system.spec.stores.postgres=null
"$helm" template humagen "$chart" -f "$chart/ci/scale-values.yaml" --set autoscaling.enabled=false --set replicaCount=2 >/dev/null
# The worker needs Postgres stores and a bucket; KEDA needs the Secret.
refuse --set worker.enabled=true
refuse -f "$chart/ci/scale-values.yaml" --set system.spec.blobs.kind=disk --set system.spec.blobs.s3=null
refuse -f "$chart/ci/scale-values.yaml" --set existingSecret=
# Several pods need a session's working files where every pod reads them: an
# isolated sandbox only with isolated working files, for the server's
# replicas and for the worker alike. One server alone may keep them.
refuse -f "$chart/ci/scale-values.yaml" --set system.spec.sandbox.kind=docker
refuse -f "$chart/ci/scale-values.yaml" --set autoscaling.enabled=false --set replicaCount=2 --set worker.enabled=false --set system.spec.sandbox.kind=docker
refuse -f "$chart/ci/scale-values.yaml" --set autoscaling.enabled=false --set system.spec.sandbox.kind=local
"$helm" template humagen "$chart" -f "$chart/ci/scale-values.yaml" --set system.spec.sandbox.kind=docker --set system.spec.execution.isolated_working_files=true >/dev/null
"$helm" template humagen "$chart" -f "$chart/ci/scale-values.yaml" --set autoscaling.enabled=false --set worker.enabled=false --set system.spec.sandbox.kind=docker >/dev/null
# Every pod is told how many processes the release runs, as server.replicas
# in the spec, so each refuses at start what it would keep to itself: four
# server replicas and eight workers at most, and nothing for one server.
"$helm" template humagen "$chart" -f "$chart/ci/scale-values.yaml" | grep -Fx '        replicas: 12' >/dev/null
if "$helm" template humagen "$chart" -f "$chart/ci/default-values.yaml" | grep -F '        replicas:' >/dev/null; then
	echo "one server was told it runs with others" >&2
	exit 1
fi
# The browser is one page and one set of sign-ins, so it belongs to one
# workspace: several platforms need it named, the name must be a platform's,
# and its tool server may not take a name the workspace already uses.
# (--set on a list replaces it, so each case names every platform.)
on="--set browser.enabled=true --set browser.image.repository=registry.example.com/humagen-browser --set browser.image.tag=1"
two="--set platforms[0].metadata.name=default --set platforms[1].metadata.name=other"
# shellcheck disable=SC2086
"$helm" template humagen "$chart" -f "$chart/ci/default-values.yaml" $two >/dev/null
# shellcheck disable=SC2086
refuse $on $two
# shellcheck disable=SC2086
refuse $on --set browser.workspace=nobody
"$helm" template humagen "$chart" -f "$chart/ci/default-values.yaml" --set 'platforms[0].metadata.name=default' --set 'platforms[0].spec.tools[0].name=browser' --set 'platforms[0].spec.tools[0].kind=mcp' >/dev/null
# shellcheck disable=SC2086
refuse $on --set 'platforms[0].metadata.name=default' --set 'platforms[0].spec.tools[0].name=browser' --set 'platforms[0].spec.tools[0].kind=mcp'
# shellcheck disable=SC2086
"$helm" template humagen "$chart" -f "$chart/ci/default-values.yaml" $on $two --set browser.workspace=other >/dev/null
# The image is not the chart's version and is published nowhere: both parts
# of its name are required. A tool server's name is one Humagen takes, and
# the port is a port, or the server would stop at start.
refuse --set browser.enabled=true
refuse --set browser.enabled=true --set browser.image.repository=r
# shellcheck disable=SC2086
refuse $on --set browser.tool=BROWSER
# shellcheck disable=SC2086
refuse $on --set browser.tool=my.browser
# shellcheck disable=SC2086
refuse $on --set browser.tool=my_browser
# shellcheck disable=SC2086
refuse $on --set-string browser.port=abc
# shellcheck disable=SC2086
refuse $on --set browser.port=99999
# The bound on output files is a size under the pod's disk, never zero.
# shellcheck disable=SC2086
refuse $on --set-string browser.outputMaxBytes=abc
# shellcheck disable=SC2086
refuse $on --set browser.outputMaxBytes=5
# shellcheck disable=SC2086
refuse $on --set browser.outputMaxBytes=3221225472
# A name that already ends in -browser at full length would make the
# browser's objects the server's.
# shellcheck disable=SC2086
refuse $on --set fullnameOverride=aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-browser
# A policy with nowhere to ask for names would leave the browser unable to
# open any page.
printf 'browser:\n  networkPolicy:\n    dns:\n      namespace: ""\n      cidrs: []\n' >"$work/no-dns.yaml"
# shellcheck disable=SC2086
refuse $on -f "$work/no-dns.yaml"
# What the chart renders for each blobs kind and stores kind.
python3 -I - "$chart" "$helm" <<'EOF'
import subprocess, sys, yaml
chart, helm = sys.argv[1:]
def render(*args):
    out = subprocess.check_output([helm, "template", "humagen", chart, "-f", chart + "/ci/default-values.yaml", *args], text=True)
    return [d for d in yaml.safe_load_all(out) if d]
def kinds(docs):
    return {d["kind"] for d in docs}
def data_volume(docs, name="humagen"):
    dep = next(d for d in docs if d["kind"] == "Deployment" and d["metadata"]["name"] == name)
    return next(v for v in dep["spec"]["template"]["spec"]["volumes"] if v["name"] == "data")
def system(docs):
    cm = next(d for d in docs if d["kind"] == "ConfigMap")
    return next(yaml.safe_load_all(cm["data"]["humagen.yaml"]))
def platforms(docs):
    cm = next(d for d in docs if d["kind"] == "ConfigMap")
    return list(yaml.safe_load_all(cm["data"]["humagen.yaml"]))[1:]
# Directory offboarding runs with its own identity and one database Secret.
directory = ["--set", "googleDirectory.enabled=true", "--set", "system.spec.stores.kind=postgres",
             "--set", "googleDirectory.customerID=C123", "--set", "googleDirectory.tenant=acme",
             "--set", "googleDirectory.reader=reader@example.iam.gserviceaccount.com",
             "--set", "googleDirectory.serviceAccountName=directory-sync", "--set", "googleDirectory.postgresSecret=sync-db"]
assert "CronJob" not in kinds(render())
job = next(d for d in render(*directory) if d["kind"] == "CronJob")
assert job["spec"]["concurrencyPolicy"] == "Forbid"
pod = job["spec"]["jobTemplate"]["spec"]["template"]["spec"]
assert pod["serviceAccountName"] == "directory-sync" and not pod["automountServiceAccountToken"]
container = pod["containers"][0]
assert container["args"] == ["authz", "sync-google-directory", "-tenant=acme", "-customer=C123",
                             "-reader=reader@example.iam.gserviceaccount.com"]
assert "envFrom" not in container
assert container["env"] == [{"name": "HUMAGEN_POSTGRES_URL", "valueFrom": {
    "secretKeyRef": {"name": "sync-db", "key": "HUMAGEN_POSTGRES_URL"}}}]
assert "volumes" not in pod and "volumeMounts" not in container

with_ca = render(*directory, "--set", "googleDirectory.postgresCAConfigMap=sync-db-ca")
job = next(d for d in with_ca if d["kind"] == "CronJob")
pod = job["spec"]["jobTemplate"]["spec"]["template"]["spec"]
assert pod["volumes"] == [{"name": "directory-postgres-ca", "configMap": {
    "name": "sync-db-ca", "items": [{"key": "ca.crt", "path": "ca.crt"}]}}]
assert pod["containers"][0]["volumeMounts"] == [{"name": "directory-postgres-ca",
    "mountPath": "/etc/humagen/directory-postgres", "readOnly": True}]
for deployment in (d for d in with_ca if d["kind"] == "Deployment"):
    volumes = deployment["spec"]["template"]["spec"].get("volumes", [])
    assert all(v.get("configMap", {}).get("name") != "sync-db-ca" for v in volumes)

for account in ["default", "humagen", "humagen-browser", "humagen-data-guard"]:
    bad = subprocess.run([helm, "template", "humagen", chart, "-f", chart + "/ci/default-values.yaml",
                          *directory, "--set", "googleDirectory.serviceAccountName=" + account], capture_output=True, text=True)
    assert bad.returncode and "dedicated service account" in bad.stderr, bad.stderr

bad = subprocess.run([helm, "template", "humagen", chart, "-f", chart + "/ci/default-values.yaml",
                      *directory, "--set", "existingSecret=sync-db"], capture_output=True, text=True)
assert bad.returncode and "dedicated PostgreSQL Secret" in bad.stderr, bad.stderr

# A guard identity must be unique even when the app uses an existing account.
guard_name = "humagen-data-guard"
guard = ["--set", "dataGuard.enabled=true", "--set", "dataGuard.image=local/guard@sha256:" + "a" * 64,
         "--set", "dataGuard.destinations[0]=local:hashing", "--set", "dataGuard.modelClaim=model",
         "--set", "dataGuard.clientTLSSecret=client", "--set", "dataGuard.serverTLSSecret=server",
         "--set", "dataGuard.policySecret=policy"]
for setting, reason in [("dataGuard.image=local/guard:test", "SHA-256 digest"),
                        ("dataGuard.serverTLSSecret=client", "distinct client and server TLS Secrets")]:
    bad = subprocess.run([helm, "template", "humagen", chart, "-f", chart + "/ci/default-values.yaml",
                          *guard, "--set", setting], capture_output=True, text=True)
    assert bad.returncode and reason in bad.stderr, bad.stderr
assert not any(d["metadata"]["name"] == guard_name for d in render())
for claim in ["", "privacy-model"]:
    resources = render(*guard, "--set-string", "dataGuard.modelClaim=" + claim)
    pod = next(d for d in resources if d["kind"] == "Deployment" and d["metadata"]["name"] == guard_name)["spec"]["template"]["spec"]
    volumes = [v["persistentVolumeClaim"] for v in pod["volumes"] if v["name"] == "model"]
    mounts = [m for m in pod["containers"][0]["volumeMounts"] if m["mountPath"] == "/model"]
    assert volumes == ([{"claimName": claim, "readOnly": True}] if claim else [])
    assert mounts == ([{"name": "model", "mountPath": "/model", "readOnly": True}] if claim else [])
# The CPU limit is 2, or the request when it is larger.
for request, limit, override in [
    ("500m", "2", []),
    ("2", "2", ["--set-string", "dataGuard.cpuRequest=2"]),
    ("2000m", "2", ["--set-string", "dataGuard.cpuRequest=2000m"]),
    ("4", "4", ["--set-string", "dataGuard.cpuRequest=4"]),
    ("4", "4", ["--set", "dataGuard.cpuRequest=4"]),
    ("2.5", "2.5", ["--set-string", "dataGuard.cpuRequest=2.5"]),
    ("3000m", "3000m", ["--set-string", "dataGuard.cpuRequest=3000m"]),
]:
    docs = render(*guard, *override)
    pod = next(d for d in docs if d["kind"] == "Deployment" and d["metadata"]["name"] == guard_name)["spec"]["template"]["spec"]
    assert pod["containers"][0]["resources"] == {
        "requests": {"cpu": request, "memory": "2Gi"},
        "limits": {"cpu": limit, "memory": "4Gi"},
    }, (override, pod["containers"][0]["resources"])
# Sized by the values: replicas, gunicorn's workers and threads, the CPU
# limit and memory. The defaults are one pod of one worker and one thread.
def guard_pod(docs):
    return next(d for d in docs if d["kind"] == "Deployment" and d["metadata"]["name"] == guard_name)
docs = render(*guard)
dep = guard_pod(docs)
env = {e["name"]: e.get("value") for e in dep["spec"]["template"]["spec"]["containers"][0]["env"]}
assert dep["spec"]["replicas"] == 1 and (env["GUARD_WORKERS"], env["GUARD_THREADS"]) == ("1", "1"), (dep["spec"], env)
assert not any(d["kind"] == "HorizontalPodAutoscaler" and d["metadata"]["name"] == guard_name for d in docs)
docs = render(*guard, "--set", "dataGuard.replicas=3", "--set", "dataGuard.workers=2", "--set", "dataGuard.threads=4",
              "--set-string", "dataGuard.cpuRequest=1", "--set-string", "dataGuard.cpuLimit=4",
              "--set", "dataGuard.memoryRequest=6Gi", "--set", "dataGuard.memoryLimit=8Gi")
dep = guard_pod(docs)
c = dep["spec"]["template"]["spec"]["containers"][0]
env = {e["name"]: e.get("value") for e in c["env"]}
assert dep["spec"]["replicas"] == 3 and (env["GUARD_WORKERS"], env["GUARD_THREADS"]) == ("2", "4"), (dep["spec"]["replicas"], env)
assert c["resources"] == {"requests": {"cpu": "1", "memory": "6Gi"}, "limits": {"cpu": "4", "memory": "8Gi"}}, c["resources"]
docs = render(*guard, "--set", "dataGuard.autoscaling.enabled=true", "--set", "dataGuard.autoscaling.maxReplicas=6")
assert "replicas" not in guard_pod(docs)["spec"], "guard autoscaling: the Deployment sets replicas"
hpa = next(d for d in docs if d["kind"] == "HorizontalPodAutoscaler" and d["metadata"]["name"] == guard_name)
assert hpa["spec"]["scaleTargetRef"]["name"] == guard_name and (hpa["spec"]["minReplicas"], hpa["spec"]["maxReplicas"]) == (1, 6), hpa["spec"]
docs = render(*guard, "--set", "dataGuard.workers=null", "--set", "dataGuard.threads=null", "--set", "dataGuard.replicas=null")
env = {e["name"]: e.get("value") for e in guard_pod(docs)["spec"]["template"]["spec"]["containers"][0]["env"]}
assert guard_pod(docs)["spec"]["replicas"] == 1 and (env["GUARD_WORKERS"], env["GUARD_THREADS"]) == ("1", "1"), "reused values: not one each"
for setting, reason in [("dataGuard.workers=0", "dataGuard.workers"), ("dataGuard.replicas=0", "dataGuard.replicas"), ("dataGuard.threads=65", "dataGuard.threads"),
                        ("dataGuard.cpuLimit=250m", "at least dataGuard.cpuRequest"),
                        ("dataGuard.autoscaling.enabled=true,dataGuard.autoscaling.minReplicas=5,dataGuard.autoscaling.maxReplicas=2", "minReplicas")]:
    bad = subprocess.run([helm, "template", "humagen", chart, "-f", chart + "/ci/default-values.yaml",
                          *guard, "--set", setting], capture_output=True, text=True)
    assert bad.returncode and reason in bad.stderr, (setting, bad.stderr)
# The client's side is the spec's: each process's connections to the guard.
assert system(render(*guard, "--set", "system.spec.data_guard.max_conns=16"))["spec"]["data_guard"] == {"max_conns": 16}
guard_docs = render(*guard, "-f", chart + "/ci/scale-values.yaml")
account = next(d for d in guard_docs if d["kind"] == "ServiceAccount" and d["metadata"]["name"] == guard_name)
assert account["automountServiceAccountToken"] is False
users = []
for d in guard_docs:
    if d["kind"] == "Deployment":
        pod = d["spec"]["template"]["spec"]
        if pod.get("serviceAccountName") == guard_name:
            assert pod["automountServiceAccountToken"] is False
            users.append(d["metadata"]["name"])
        else:
            container = pod["containers"][0]
            assert {"-require-chat-guard", "-require-embedding-guard"} <= set(container["args"])
            env = {e["name"]: e.get("value") for e in container["env"]}
            assert env["HUMAGEN_DATA_GUARD_URL"] == "https://" + guard_name + ":8443"
            mounts = {m["mountPath"]: m for m in container["volumeMounts"]}
            client_mount = mounts[env["HUMAGEN_DATA_GUARD_TLS"]]
            assert client_mount["readOnly"]
            secrets = {v["name"]: v["secret"]["secretName"] for v in pod["volumes"] if "secret" in v}
            assert secrets[client_mount["name"]] == "client" and "server" not in secrets.values()
assert users == [guard_name], users
bad = subprocess.run([helm, "template", "humagen", chart, "-f", chart + "/ci/default-values.yaml", *guard,
                      "--set", "serviceAccount.create=false", "--set", "serviceAccount.name=" + guard_name], capture_output=True, text=True)
assert bad.returncode and "different service account" in bad.stderr, bad.stderr

# The browser: off, nothing of it is rendered; on, one pod only this
# release's pods reach, and its tool server in the one workspace it is for.
ON = ["--set", "browser.enabled=true", "--set", "browser.image.repository=registry.example.com/humagen-browser", "--set", "browser.image.tag=1"]
def browser(docs, name="humagen-browser"):
    return {d["kind"]: d for d in docs if d["metadata"]["name"] == name}
docs = render()
assert not [d for d in docs if d["metadata"]["name"].endswith("-browser")], "browser off: something was rendered"
assert not any("tools" in p.get("spec", {}) for p in platforms(docs)), "browser off: a tool server was added"
docs = render(*ON)
named = browser(docs)
assert set(named) == {"ServiceAccount", "Service", "Deployment", "NetworkPolicy"}, sorted(named)
assert named["ServiceAccount"]["automountServiceAccountToken"] is False
pod = named["Deployment"]["spec"]["template"]["spec"]
c = pod["containers"][0]
assert c["image"] == "registry.example.com/humagen-browser:1", c["image"]
assert pod["automountServiceAccountToken"] is False and named["Deployment"]["spec"]["replicas"] == 1
assert c["securityContext"]["readOnlyRootFilesystem"] and c["securityContext"]["capabilities"]["drop"] == ["ALL"]
assert "httpGet" not in c["readinessProbe"], "the browser refuses a probe's Host: probe the port"
assert c["resources"]["limits"] == {"memory": "2Gi", "ephemeral-storage": "2Gi"}, c["resources"]
env = {e["name"]: e["value"] for e in c["env"]}
hosts = env["HUMAGEN_BROWSER_ALLOWED_HOSTS"].split(",")
assert int(env["HUMAGEN_BROWSER_OUTPUT_MAX_BYTES"]) < 2 * 1024**3, "the output files may pass the pod's disk"
tool = platforms(docs)[0]["spec"]["tools"][0]
assert tool["name"] == "browser" and tool["mcp"]["transport"] == "http", tool
endpoint = tool["mcp"]["endpoint"]
assert endpoint == "http://humagen-browser:8931/mcp", endpoint
assert endpoint.split("/")[2] in hosts, "the server would refuse the endpoint's own Host"
assert len(tool["mcp"]["accept"]) == 13 and all(t["class"] == "write" and len(t["schema_hash"]) == 64 for t in tool["mcp"]["accept"])
def check_policy(policy):
    assert policy["policyTypes"] == ["Ingress", "Egress"]
    assert [p["port"] for p in policy["ingress"][0]["ports"]] == [8931]
    names = sorted(f["podSelector"]["matchLabels"]["app.kubernetes.io/name"] for f in policy["ingress"][0]["from"])
    assert names == ["humagen", "humagen-worker"], names
    assert len(policy["egress"]) == 2
    dns, out = policy["egress"]
    # Names are asked of the cluster's resolvers, never of any address.
    assert dns["to"], "the DNS rule reaches every address"
    assert sorted({p["port"] for p in dns["ports"]}) == [53]
    block = out["to"][0]["ipBlock"]
    assert block["cidr"] == "0.0.0.0/0"
    for cidr in ["10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16", "100.64.0.0/10", "127.0.0.0/8", "168.63.129.16/32", "198.18.0.0/15", "240.0.0.0/4", "0.0.0.0/8"]:
        assert cidr in block["except"], cidr + " is not refused"
    assert [p["port"] for p in out["ports"]] == [80, 443], out["ports"]
check_policy(named["NetworkPolicy"]["spec"])
# Reused values from before the browser carry none of its keys but the ones
# set by name. The policy and every bound are then the defaults, never off.
docs = render(*ON, "--set", "browser.networkPolicy=null", "--set", "browser.resources=null", "--set", "browser.port=null", "--set", "browser.tool=null", "--set", "browser.outputMaxBytes=null")
named = browser(docs)
assert "NetworkPolicy" in named, "reused values: the browser has no network policy"
check_policy(named["NetworkPolicy"]["spec"])
c = named["Deployment"]["spec"]["template"]["spec"]["containers"][0]
assert c["resources"]["limits"] == {"memory": "2Gi", "ephemeral-storage": "2Gi"}, "reused values: no limits"
# An empty list of ports is not every port.
docs = render(*ON, "--set", "browser.networkPolicy.ports=null")
check_policy(browser(docs)["NetworkPolicy"]["spec"])
# Off only by name.
docs = render(*ON, "--set", "browser.networkPolicy.enabled=false", "--set", "browser.tool=web", "--set", "browser.port=9000")
assert "NetworkPolicy" not in kinds(docs), "browser.networkPolicy off: a policy was rendered"
tool = platforms(docs)[0]["spec"]["tools"][0]
assert (tool["name"], tool["mcp"]["endpoint"]) == ("web", "http://humagen-browser:9000/mcp"), tool
# A long name never makes the browser's objects the server's own.
long = "a" * 63
docs = render(*ON, "--set", "fullnameOverride=" + long)
names = [(d["kind"], d["metadata"]["name"]) for d in docs]
assert len(names) == len(set(names)), "two objects of one kind share a name"
named = browser(docs, "a" * 55 + "-browser")
assert set(named) >= {"Service", "Deployment"}, sorted(named)
tool = platforms(docs)[0]["spec"]["tools"][0]
assert tool["mcp"]["endpoint"].split("/")[2] in next(e["value"] for e in named["Deployment"]["spec"]["template"]["spec"]["containers"][0]["env"] if e["name"] == "HUMAGEN_BROWSER_ALLOWED_HOSTS").split(",")
docs = render(*ON, "--set", "nameOverride=" + long)
server = next(d for d in docs if d["kind"] == "Deployment" and "browser" not in d["metadata"]["name"])
b = next(d for d in docs if d["kind"] == "Deployment" and d["metadata"]["name"].endswith("-browser"))
assert server["spec"]["selector"]["matchLabels"] != b["spec"]["selector"]["matchLabels"], "the browser has the server's selector"
docs = render()
assert "PersistentVolumeClaim" in kinds(docs), "disk blobs: no claim"
assert "persistentVolumeClaim" in data_volume(docs), "disk blobs: data is not the claim"
assert system(docs)["spec"]["bus"] == {"kind": "postgres"}, "postgres stores: bus is not postgres"
dep = next(d for d in docs if d["kind"] == "Deployment")
c = dep["spec"]["template"]["spec"]["containers"][0]
assert c["readinessProbe"]["httpGet"]["path"] == "/readyz", "readiness is not /readyz"
assert c["livenessProbe"]["httpGet"]["path"] == "/healthz", "liveness is not /healthz"
assert dep["spec"]["template"]["spec"]["terminationGracePeriodSeconds"] > 40
docs = render("--set", "system.spec.blobs.kind=s3", "--set", "system.spec.blobs.s3.bucket=b")
assert "PersistentVolumeClaim" not in kinds(docs), "s3 blobs: a claim was made"
assert data_volume(docs) == {"name": "data", "emptyDir": {}}, "s3 blobs: data is not an emptyDir"
docs = render("--set", "system.spec.blobs.kind=s3", "--set", "system.spec.blobs.s3.bucket=b", "--set", "persistence.existingClaim=mine")
assert data_volume(docs)["persistentVolumeClaim"]["claimName"] == "mine", "existingClaim ignored"
docs = render("--set", "system.spec.stores.kind=memory", "--set", "system.spec.stores.postgres=null")
assert "bus" not in system(docs)["spec"], "memory stores: a bus was set"
docs = render("-f", chart + "/ci/scale-values.yaml")
pg = system(docs)["spec"]["stores"]["postgres"]
assert (pg["max_conns"], pg["min_conns"]) == (10, 2), "the pool's size did not reach the spec: %r" % pg
dep = next(d for d in docs if d["kind"] == "Deployment" and d["metadata"]["name"] == "humagen")
assert "replicas" not in dep["spec"], "autoscaling: the Deployment sets replicas"
worker = next(d for d in docs if d["kind"] == "Deployment" and d["metadata"]["name"] == "humagen-worker")
assert worker["spec"]["template"]["spec"]["containers"][0]["args"][:2] == ["worker", "-f=/etc/humagen/humagen.yaml"]
assert "replicas" not in worker["spec"], "keda: the worker sets replicas"
for kind in ("HorizontalPodAutoscaler", "ScaledObject", "TriggerAuthentication", "PodDisruptionBudget"):
    assert kind in kinds(docs), kind
so = next(d for d in docs if d["kind"] == "ScaledObject")
assert "authenticationRef" in so["spec"]["triggers"][0], "keda: no TriggerAuthentication reference"
# KEDA keeps one worker per execution.concurrency queued runs, unless
# targetQueryValue names another number.
assert system(docs)["spec"]["execution"]["concurrency"] == 4
assert so["spec"]["triggers"][0]["metadata"]["targetQueryValue"] == "4"
for args, want in [(["--set", "system.spec.execution.concurrency=12"], "12"),
                   (["--set", "system.spec.execution.concurrency=null"], "4"),
                   (["--set", "system.spec.execution.concurrency=12", "--set", "worker.keda.targetQueryValue=3"], "3")]:
    t = next(d for d in render("-f", chart + "/ci/scale-values.yaml", *args) if d["kind"] == "ScaledObject")["spec"]["triggers"][0]
    assert t["metadata"]["targetQueryValue"] == want, (args, t["metadata"])
env = ["--set", "existingSecret=", "--set", "worker.keda.connectionFromEnv=HUMAGEN_POSTGRES_URL",
       "--set", "extraEnv[0].name=HUMAGEN_POSTGRES_URL", "--set", "extraEnv[0].value=postgres://u@proxy:5432/db"]
docs = render("-f", chart + "/ci/scale-values.yaml", *env)
assert "TriggerAuthentication" not in kinds(docs), "keda connectionFromEnv: a TriggerAuthentication was made"
t = next(d for d in docs if d["kind"] == "ScaledObject")["spec"]["triggers"][0]
assert t["metadata"]["connectionFromEnv"] == "HUMAGEN_POSTGRES_URL" and "authenticationRef" not in t, "keda connectionFromEnv: trigger"
svc = next(d for d in docs if d["kind"] == "Service")
assert all(not k.endswith("worker") for k in svc["spec"]["selector"].values()), "the Service selects workers"
# Production uses the proxy only as a network hop. Both processes consume
# the same typed IAP configuration without opting into development sign-in.
iap = ["-f", chart + "/ci/scale-values.yaml", "-f", chart + "/ci/tailscale-values.yaml",
       "--set", "development.tailscaleSignIn=false", "--set", "system.spec.auth.kind=iap",
       "--set", "system.spec.auth.iap.audience=/projects/123/global/backendServices/456",
       "--set", "system.spec.auth.iap.domain=withhumagen.com"]
oidc = render("-f", chart + "/ci/tailscale-values.yaml", "--set", "development.tailscaleSignIn=false",
              "--set", "system.spec.auth.kind=oidc", "--set-json",
              'system.spec.auth.oidc={"issuer":"https://idp.example.com","client_id":"humagen","audience":"humagen"}')
api = next(d for d in oidc if d["kind"] == "Deployment")["spec"]["template"]["spec"]["containers"][0]
assert system(oidc)["spec"]["auth"]["kind"] == "oidc" and "-addr=127.0.0.1:8080" in api["args"]
assert "-development-tailscale-sign-in" not in api["args"]
docs = render(*iap)
auth = system(docs)["spec"]["auth"]
assert auth["kind"] == "iap" and auth["iap"]["domain"] == "withhumagen.com"
assert auth["iap"]["audience"] == "/projects/123/global/backendServices/456"
for workload in (d for d in docs if d["kind"] == "Deployment"):
    args = workload["spec"]["template"]["spec"]["containers"][0]["args"]
    assert "-development-tailscale-sign-in" not in args and "-f=/etc/humagen/humagen.yaml" in args
    if "serve" in args:
        assert "-addr=127.0.0.1:8080" in args, "the IAP listener must be on loopback"
docs = render("-f", chart + "/ci/scale-values.yaml", "-f", chart + "/ci/tailscale-values.yaml")
for workload in (d for d in docs if d["kind"] == "Deployment"):
    args = workload["spec"]["template"]["spec"]["containers"][0]["args"]
    assert "-development-tailscale-sign-in" in args, "local tailscale: API and worker need the development flag"
docs = render("-f", chart + "/ci/tailscale-values.yaml")
dep = next(d for d in docs if d["kind"] == "Deployment")
names = [c["name"] for c in dep["spec"]["template"]["spec"]["containers"]]
assert "tailscale-proxy" in names, "tailscale: no proxy container"
c = dep["spec"]["template"]["spec"]["containers"][0]
assert "-development-tailscale-sign-in" in c["args"], "local tailscale: missing development opt-in"
assert "-addr=127.0.0.1:8080" in c["args"], "tailscale: humagen is not on loopback"
assert c["readinessProbe"]["exec"]["command"][-1] == "http://127.0.0.1:8080/readyz", "tailscale: readiness path"
svc = next(d for d in docs if d["kind"] == "Service")
assert [p["name"] for p in svc["spec"]["ports"]] == ["webhooks"], "tailscale: the Service exposes humagen"
print("chart renders ok")
EOF
refuse --set system.spec.auth.oidc.issuer=
"$helm" template humagen "$chart" -f "$chart/ci/default-values.yaml" --set image.tag=sha-abc123 >/dev/null
"$helm" template humagen "$chart" -f "$chart/ci/default-values.yaml" --set image.tag=v0.21.0 >/dev/null
# A new install is named for humagen.
"$helm" template humagen "$chart" -f "$chart/ci/default-values.yaml" | grep -q '^  name: humagen$' || {
	echo "a new install is not named humagen"
	exit 1
}
python3 -I "$root/deploy/helm/reused_values_test.py" "$chart" "$helm" "$humagen"
echo "chart ok"
