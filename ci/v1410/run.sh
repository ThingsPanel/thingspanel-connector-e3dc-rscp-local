#!/usr/bin/env bash
set -Eeuo pipefail
umask 077
# Do not run on a workstation. This job uses a disposable GitHub-hosted runner.
[[ "${GITHUB_ACTIONS:-}" == true && "${RUNNER_OS:-}" == Linux && "${RUNNER_ARCH:-}" == X64 ]]
[[ "$(id -u)" == 0 ]]
[[ "$TP819_PROJECT" =~ ^tp819-ci-[0-9]+-[0-9]+$ ]]
[[ "$TP819_LAB_DIR" == "$RUNNER_TEMP/$TP819_PROJECT/stack" && "$TP819_EVIDENCE" == "$RUNNER_TEMP/$TP819_PROJECT/evidence" ]]
REPO=$(pwd -P)
CI="$REPO/ci/v1410"
BASE=$(dirname "$TP819_LAB_DIR")
mkdir -m 700 -p "$TP819_LAB_DIR" "$TP819_EVIDENCE" "$BASE/private"
# Only fixed stage statements and validated identifiers reach the uploaded artifact.
E="$TP819_EVIDENCE/acceptance.txt"
: > "$E"
STAGE=initialization
note(){ printf '%s\n' "$*" | tee -a "$E"; }
step(){ STAGE="$1"; shift; note "START $STAGE"; "$@" > "$BASE/private/$STAGE.log" 2>&1; note "PASS $STAGE"; }
finish(){
  rc=$?; set +e
  if ((rc)); then note "FAIL $STAGE exit=$rc (private logs withheld; no later acceptance gates claimed)"; fi
  if [[ -f "$TP819_LAB_DIR/docker-compose.yml" && -f "$TP819_LAB_DIR/.env" ]]; then
    if [[ "$STAGE" == start-official-stack ]]; then
      (cd "$TP819_LAB_DIR" && python3 - <<'PYDIAG'
import subprocess,re
# Classify only fixed error categories. Do not echo log lines or payloads.
for service in ('broker-owner','notification-core','notification-smtp','notification-gateway','encore-api','backend','mosquitto','thingsvis-studio'):
 p=subprocess.run(['docker','compose','logs','--no-color','--tail','100',service],stdout=subprocess.PIPE,stderr=subprocess.DEVNULL,text=True,timeout=12)
 for category,pattern in [('file-permission-denied',r'permission denied|operation not permitted'),('file-missing',r'no such file or directory'),('db-auth-failure',r'password authentication failed'),('connection-refused',r'connection refused'),('tls-error',r'x509:|tls:')]:
  if re.search(pattern,p.stdout,re.I): print(f'DIAG {service} {category}')
PYDIAG
      ) 2>/dev/null >> "$E" || true
    fi
    (cd "$TP819_LAB_DIR" && docker compose ps --format '{{.Service}} {{.State}} {{.Health}}') 2>/dev/null >> "$E"
  fi
  # Runner is ephemeral; stopping only this uniquely named disposable stack.
  docker rm -f "$TP819_PROJECT-simulator" > /dev/null 2>&1 || true
  docker rm -f "tp-agent-$TP819_PROJECT" > /dev/null 2>&1 || true
  if [[ -f "$TP819_LAB_DIR/docker-compose.yml" && -f "$TP819_LAB_DIR/.env" ]]; then
    (cd "$TP819_LAB_DIR" && docker compose down --volumes --remove-orphans) > /dev/null 2>&1 || true
  fi
  rm -rf -- "$BASE/private" "$TP819_LAB_DIR"
  exit "$rc"
}
trap finish EXIT
note "P011 exact packaged platform acceptance: Linux x86_64 GitHub-hosted Docker Engine, no registry/market publication, synthetic fixtures only"
note "source $(git rev-parse HEAD)"
note "installer v1.4.10 commit a2c8b50b8caea78b704056494ee2a0445151c03b (frontend 1.4.10; backend/encore/broker 1.4.9)"
# codeload gzip bytes can differ across regions; verify the actual immutable Git
# object and release tag, then archive just the verified tree.
STAGE=release-source
git init -q "$BASE/private/installer-source"
git -C "$BASE/private/installer-source" remote add origin https://github.com/ThingsPanel/thingspanel-installer.git
step fetch-official-release git -C "$BASE/private/installer-source" fetch --depth=1 origin refs/tags/v1.4.10
STAGE=release-commit
actual=$(git -C "$BASE/private/installer-source" rev-parse 'FETCH_HEAD^{commit}')
[[ "$actual" == 'a2c8b50b8caea78b704056494ee2a0445151c03b' ]]
git -C "$BASE/private/installer-source" archive --format=tar "$actual" | tar -xf - -C "$TP819_LAB_DIR"
note "PASS pinned release tag/commit $actual"
cd "$TP819_LAB_DIR"
step prepare-isolated-stack python3 "$CI/prepare_stack.py" "$PWD"
step native-prepare python3 config/native/prepare.py
# Rendered Compose includes credentials, never write it into evidence.
STAGE=compose-isolation
python3 - <<'PY' > "$BASE/private/compose-isolation.log" 2>&1
import json,subprocess
x=json.loads(subprocess.check_output(['docker','compose','config','--format','json']))
assert not x['services']['postgres'].get('ports') and not x['services']['redis'].get('ports')
for service in x['services'].values():
 for p in service.get('ports',[]): assert p.get('host_ip')=='127.0.0.1'
assert x['networks']['thingspanel_network']['ipam']['config'][0]['subnet']=='172.31.219.0/24'
PY
note 'PASS Compose isolation (loopback only; private DB/Redis/network)'
STAGE=native-private-file-ownership
python3 - <<'PYOWN' > "$BASE/private/native-private-file-ownership.log" 2>&1
import pathlib, stat
root=pathlib.Path('config/native')
b=root/'broker'
s=b.stat()
assert s.st_uid==0 and s.st_gid==1883 and stat.S_IMODE(s.st_mode)==0o750
for name in ('owner.pem','plugin-token','services.json','owner-tokens.json'):
 s=(b/name).stat()
 assert (s.st_uid,s.st_gid,stat.S_IMODE(s.st_mode))==(1883,1883,0o440), name
for p in [*root.glob('notification-*.pem'),root/'internal.key']:
 s=p.stat()
 assert s.st_uid==0 and stat.S_IMODE(s.st_mode)==0o600,p.name
PYOWN
note 'PASS native Linux private file ownership (broker 1883:1883; root-only notification identities)'
step pull-official-images docker compose pull
step native-bootstrap python3 config/native/prepare.py --bootstrap
step start-official-stack docker compose up -d --pull never --wait --wait-timeout 360
step verify-official-platform python3 config/native/prepare.py --verify
STAGE=platform-version
python3 - <<'PY' > "$BASE/private/platform-version.log" 2>&1
import json,urllib.request
p='http://127.0.0.1:58140'
op=urllib.request.build_opener(urllib.request.ProxyHandler({}))
with op.open(p+'/api/v1/sys_version',timeout=15) as r: v=json.load(r)
assert v.get('data',v).get('version')=='v1.4.9'
with op.open(p+'/automation-core/v1/health',timeout=15) as r: h=json.load(r)
assert h['status']=='ok' and h['database']=='ok'
PY
note 'PASS actual platform Web/native APIs, scheduler, notification authentication, backend API v1.4.9'
# Validate the exact official AMD64 Agent binary against the signed release catalog, not a patched candidate.
mkdir -m 700 "$BASE/private/trust" "$BASE/private/catalog"
STAGE=official-agent-verification
python3 - <<'PY' > "$BASE/private/trust-material.log" 2>&1
import pathlib,sys
sys.path.insert(0,str(pathlib.Path('config/native').resolve()))
import update
p=pathlib.Path('../private/trust/official.pem').resolve(); p.write_bytes(update.PLUGIN_TRUST_PEM)
PY
OFFICIAL_CATALOG="$PWD/plugins/connectors/catalog-linux-amd64.json"
step official-signed-catalog python3 tools/plugin_catalog.py verify --trust-root "$BASE/private/trust/official.pem" --catalog "$OFFICIAL_CATALOG"
STAGE=official-catalog-pin
python3 - "$OFFICIAL_CATALOG" <<'PY' > "$BASE/private/catalog-pin.log" 2>&1
import json,sys
c=json.load(open(sys.argv[1])); assert c['release_tag']=='plugin-connectors-v1.0.2' and c['target_platform']=='linux/amd64'
assert c['agent_sha256']=='baf9c6f92c012e97fe4797d029ffd16b3484ccbbcb097ff580699ccd08473656'
PY
step official-agent-download curl --proto '=https' --tlsv1.2 -fLsS --retry 3 --max-time 180 'https://github.com/ThingsPanel/thingspanel-installer/releases/download/plugin-connectors-v1.0.2/tp-agent-linux-amd64' -o "$BASE/private/tp-agent-linux-amd64"
STAGE=official-agent-checksum
printf '%s  %s\n' 'baf9c6f92c012e97fe4797d029ffd16b3484ccbbcb097ff580699ccd08473656' "$BASE/private/tp-agent-linux-amd64" | sha256sum -c --status
chmod 700 "$BASE/private/tp-agent-linux-amd64"
note 'PASS official unmodified linux/amd64 Agent SHA256 baf9c6f92c012e97fe4797d029ffd16b3484ccbbcb097ff580699ccd08473656 (release plugin-connectors-v1.0.2; architecture-specific binary, no embedded VCS revision)'
# Immutable existing candidate from source b21aec9, independently verified in
# read-only run 52421101768. No rebuild, alternate tag, or fallback.
[[ "$P011_CANDIDATE_REF" == ghcr.io/thingspanel/thingspanel-connector-e3dc-rscp-local@sha256:f5978f2054acda927fcc1b5148b558e3fba1192599505b86fffb290b231d6846 ]]
[[ "$P011_CANDIDATE_CONFIG" == sha256:25d965dd0da7f95fd562dd21a1fb84624847dc744ad0ec5cc49b6683184a2f2b ]]
[[ "$P011_CANDIDATE_APP" == sha256:f907cb2e8e40d4fc10514597ba2f6eb282414909f1ce4e9636fd086d276a2295 ]]
step pull-exact-candidate docker pull --platform linux/amd64 "$P011_CANDIDATE_REF"
STAGE=image-policy
IMAGE=$(docker image inspect "$P011_CANDIDATE_REF" --format '{{.Id}}')
[[ "$IMAGE" == "$P011_CANDIDATE_CONFIG" ]]
python3 - "$P011_CANDIDATE_REF" "$REPO" "$BASE/private" <<'PYIMAGE' > "$BASE/private/image-policy.log" 2>&1
import hashlib,json,subprocess,sys,pathlib,os,re
ref,repo,private=sys.argv[1:]
x=json.loads(subprocess.check_output(['docker','image','inspect',ref]))[0]; assert x['Os']=='linux' and x['Architecture']=='amd64'
c=x['Config']; assert not c.get('Labels') and not c.get('Volumes') and not c.get('OnBuild')
assert c.get('User')=='65534:65534' and c.get('Entrypoint')==['/app'] and set(c.get('ExposedPorts',{}))=={'9001/tcp'}
cid=subprocess.check_output(['docker','create','--platform','linux/amd64',ref],text=True).strip();assert re.fullmatch(r'[0-9a-f]{64}',cid)
p=pathlib.Path(private)/'candidate-bytecheck';p.mkdir();repo=pathlib.Path(repo)
try:
 subprocess.run(['docker','cp',cid+':/app',str(p/'app')],check=True)
 subprocess.run(['docker','cp',cid+':/licenses',str(p/'licenses')],check=True)
 def sha(path):return 'sha256:'+hashlib.sha256(path.read_bytes()).hexdigest()
 assert sha(p/'app')==os.environ['P011_CANDIDATE_APP']
 first={'LICENSE': 'sha256:cfc7749b96f63bd31c3c42b5c471bf756814053e847c10f3eb003417bc523d30', 'LICENSE_SCOPE.md': 'sha256:31b35be4e5c3871dc6133f8570f68ace2d22f5061c2d7caf28bbe7e5895d9fbf', 'NOTICE': 'sha256:3a03496ad91c9f587233401330138c9472a11051e236d22d7656b78413bc253f'}
 for name,digest in first.items():
  assert sha(p/'licenses'/name)==digest and (p/'licenses'/name).read_bytes()==(repo/name).read_bytes()
 go={'go-build-toolchain-LICENSE.txt': 'sha256:2d36597f7117c38b006835ae7f537487207d8ec407aa9d9980794b2030cbc067', 'go-build-toolchain-PATENTS.txt': 'sha256:96f408bfae65bf137fc2525d3ecb030271c50c1e90799f87abf8846d8dd505cc'}
 for name,digest in go.items():assert sha(p/'licenses'/'third-party'/name)==digest
 third={f.relative_to(repo/'licenses').as_posix():f for f in (repo/'licenses').rglob('*') if f.is_file()};assert len(third)==12
 for name,src in third.items():assert (p/'licenses'/'third-party'/name).read_bytes()==src.read_bytes()
 assert {f.relative_to(p/'licenses').as_posix() for f in (p/'licenses').rglob('*') if f.is_file()}==set(first)|{'third-party/'+name for name in set(third)|set(go)}
finally:subprocess.run(['docker','rm',cid],check=True,stdout=subprocess.DEVNULL)
PYIMAGE
note "PASS immutable candidate $P011_CANDIDATE_REF exact config $IMAGE and /app $P011_CANDIDATE_APP linux/amd64; rootless policy and all source/toolchain license bytes; no connector image rebuild"
step image-license-policy docker run --rm --network none --read-only --cap-drop ALL --security-opt no-new-privileges --entrypoint /bin/sh "$IMAGE" -c 'test "$(id -u):$(id -g)" = 65534:65534 && test -s /licenses/LICENSE && test -s /licenses/LICENSE_SCOPE.md && test -s /licenses/NOTICE && test -s /licenses/third-party/go-build-toolchain-LICENSE.txt && test -s /licenses/third-party/go-build-toolchain-PATENTS.txt && test -s /licenses/third-party/go-rscp-v0.2.3-reference-MIT.txt && test -s /licenses/third-party/rijndael256-MIT.txt && test -s /licenses/third-party/thingspanel-sdk/LICENSE_SCOPE.md'
# Signed operator catalog with a unique key for this disposable runner only.
step lab-signing-key openssl genpkey -algorithm EC -pkeyopt ec_paramgen_curve:P-256 -out "$BASE/private/trust/lab-only-key.pem"
step lab-public-root openssl pkey -in "$BASE/private/trust/lab-only-key.pem" -pubout -out "$BASE/private/trust/lab-only-root.pem"
python3 - "$CI/catalog-entry.json" "$BASE/private/catalog-entry.json" "$IMAGE" <<'PY'
import json,sys
p=json.load(open(sys.argv[1])); p['image_id']=sys.argv[3]; json.dump(p,open(sys.argv[2],'w'))
PY
step lab-sign-catalog python3 tools/plugin_catalog.py publish --key "$BASE/private/trust/lab-only-key.pem" --out "$BASE/private/catalog" --version "$TP819_PROJECT" --plugin-file "$BASE/private/catalog-entry.json"
step lab-verify-catalog python3 tools/plugin_catalog.py verify --trust-root "$BASE/private/trust/lab-only-root.pem" --catalog "$BASE/private/catalog/plugin-catalog.json"
# Simulator has no exposed port; P011 uses explicit operator approval of one /32 fixture.
step build-simulator env CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go -C "$REPO" build -trimpath -o "$BASE/private/simulator" ./cmd/labsim
chmod 755 "$BASE/private/simulator"
mkdir -m755 "$BASE/private/fixture-state"
printf '%s\n' '{"phase":"baseline"}' > "$BASE/private/fixture-state/state.json"
chmod 644 "$BASE/private/fixture-state/state.json"
step start-simulator docker run -d --name "$TP819_PROJECT-simulator" --network "${TP819_PROJECT}_thingspanel_network" --ip 172.31.219.240 --user 65534:65534 --read-only --cap-drop ALL --security-opt no-new-privileges --mount "type=bind,source=$BASE/private/simulator,target=/app,readonly" --mount "type=bind,source=$BASE/private/fixture-state,target=/fixture,readonly" --env P011_LAB_STATE=/fixture/state.json --entrypoint /app alpine@sha256:bc21487101ae47172509130ee1092cc273a831968d64b617776d1f69c81e42ab
step start-official-agent python3 tools/agent_host.py up --stack-dir "$PWD" --agent-dir "$PWD/.tp-agent" --agent-bin "$BASE/private/tp-agent-linux-amd64" --catalog "$BASE/private/catalog/plugin-catalog.json" --trust-root "$BASE/private/trust/lab-only-root.pem" --agent-image 'registry.cn-hangzhou.aliyuncs.com/thingspanel/thingspanel-go@sha256:eb1409e8804845420f634a74c314ffc6debd580e52c19d4e6ce8cb8d8e7b0281' --network "${TP819_PROJECT}_thingspanel_network" --defer-scope-watcher
STAGE=actual-install
# Capture only fixed, non-secret install fields even on a failing activation.
set +e
P011_LOCAL_IMAGE_ID="$IMAGE" python3 "$CI/lab_install_p011.py" > "$BASE/private/install.log" 2>&1
install_rc=$?
set -e
python3 "$CI/install_evidence.py" "$BASE/private/install.log" >> "$E"
python3 "$CI/activation_evidence.py" >> "$E"
if ((install_rc)); then exit "$install_rc"; fi
grep -E '^PASS (required operator CIDR without default|missing and invalid CIDRs keep pending_config with no runtime|explicit fixture CIDR accepted through actual install config)$' "$BASE/private/install.log" >> "$E" || true
note 'PASS official API install state enabled; not merely a health probe'
step runtime-contract python3 "$CI/runtime_contract.py" "$IMAGE"
cat "$BASE/private/runtime-contract.log" >> "$E"
step actual-tenant-discovery-bind python3 "$CI/p011_bind.py"
step refresh-broker-scope python3 tools/scope_sync.py once --stack-dir "$PWD"
STAGE=actual-readback-unbind
set +e
python3 "$CI/readback.py" > "$BASE/private/readback.log" 2>&1
readback_rc=$?
set -e
# Accept only the exact, fixed test-gate lines; no raw API payloads or tracebacks.
grep -E '^PASS (GRID|PV|BAT) (bound device discovery|exact (recovery )?current values through tenant API|exact (recovery )?history data through tenant API|online (after recovery )?through tenant API|unbound device discovery|offline for (non_user|bad_crc|wrong_serial)|unchanged current/history for (non_user|bad_crc|wrong_serial))$' "$BASE/private/readback.log" >> "$E" || true
grep -E '^PASS (no fixture polling after all three unbind and drain|distinct actual per-device vouchers and foreign tenant read rejected)$' "$BASE/private/readback.log" >> "$E" || true
if ((readback_rc)); then exit "$readback_rc"; fi
note 'PASS actual-readback-unbind'
STAGE=fixture-audit
note "START $STAGE"
set +e
python3 "$CI/fixture_audit.py" > "$BASE/private/fixture-audit.log" 2>&1
audit_rc=$?
set -e
grep -E '^FIXTURE_AUDIT_FAIL (log_size|unapproved_event|ready_count|missing_denied_close|missing_non_user_close|missing_(baseline|bad_crc|wrong_serial|recovery)_(grid|pv|battery)|not_running|unavailable)$' "$BASE/private/fixture-audit.log" >> "$E" || true
if ((audit_rc)); then exit "$audit_rc"; fi
grep -Fx 'PASS independent encrypted simulator observed all exact query phases; denied authentication and elevated role closed before identity/read; no unapproved or extra request' "$BASE/private/fixture-audit.log" >> "$E"
note "PASS $STAGE"
note 'PASS three synthetic RSCP usages: real tenant discovery/binding, current/history, online/offline/recovery and unbind verified'
note 'PASS EXACT PACKAGED PLATFORM ACCEPTANCE (synthetic-device test); physical hardware and formal signed default release NOT tested'
