"""Exercise the update decision logic offline, without Docker, root or a registry."""
import os
from pathlib import Path
import re
import subprocess
import sys

root = Path(__file__).resolve().parent.parent
script = (root / "deploy/update.sh").read_text(encoding="utf-8")
lock = 'exec 9>"/run/uriexpress-update.lock"'
assert script.count(lock) == 1
script = script.replace(lock, "exec 9>/dev/null")
repo = "ghcr.io/example/uri.express"
new, old = (repo + "@sha256:" + char * 64 for char in "ab")
stubs = r"""
stat() { echo 0; }
find() {
    if [ "$1" = .env ] && [ "$4" = -perm ] && [ "$5" = /077 ] && [ "$scenario" = unsafe ]; then
        echo .env
    fi
}
flock() { return 0; }
cosign() {
    [ "$1 $2 $3 $4" = 'verify --certificate-oidc-issuer https://token.actions.githubusercontent.com --certificate-identity-regexp' ] || exit 10
    printf 'verify %s %s\n' "$6" "$5" >&2
    [ "$6" != "$rejected" ]
}
docker() {
    case "$1 $2" in
        'pull '*)
            [ "$scenario" != missing ] || return 0
            echo "Digest: ${target#*@}" ;;
        'image inspect') echo new-id ;;
        'compose ps') echo container ;;
        'inspect --format')
            case "$3" in
                *Config.Image*) echo "$prior" ;;
                *) if [ "$scenario" = current ]; then echo new-id; else echo old-id; fi ;;
            esac ;;
        'compose up')
            echo "start $URIEXPRESS_IMAGE" >&2
            [ "$scenario" != rollback ] || [ "$URIEXPRESS_IMAGE" = "$prior" ] ;;
        *) exit 11 ;;
    esac
}
"""


def check(scenario, request, code, expected, reject=""):
    result = subprocess.run(
        [*(sys.argv[1:] or ["sh"]), "-c", stubs + script, "deploy/update.sh", request],
        cwd=root, text=True, capture_output=True, timeout=15,
        env=dict(os.environ, scenario=scenario, target=new, prior=old, rejected=reject),
    )
    actions = []
    for line in result.stderr.splitlines():
        if line.startswith("verify "):
            _, image, identity = line.split()
            signer = "https://github.com/Example/Uri.Express/.github/workflows/release.yml@refs/tags/v1.2.3"
            assert re.fullmatch(identity, signer), identity
            assert not re.fullmatch(identity, signer.replace("Uri.Express", "UriXExpress")), identity
            if request.endswith(":v1.2.3") and image == new:
                assert not re.fullmatch(identity, signer.replace("v1.2.3", "v1.2.4"))
            actions.append(("verify", image))
        elif line.startswith("start "):
            actions.append(("start", line.split()[1]))
    assert result.returncode == code and actions == expected, (scenario, result, actions)


latest = repo + ":latest"
verified = [("verify", new), ("verify", old)]
check("unsafe", latest, 1, [])
check("missing", latest, 1, [])
check("invalid", repo + ":other", 1, [])
check("unsigned", latest, 1, [("verify", new)], new)
check("untrusted-previous", latest, 1, verified, old)
check("current", latest, 0, [("verify", new)])
check("upgrade", repo + ":v1.2.3", 0, verified + [("start", new)])
check("rollback", new, 1, verified + [("start", new), ("start", old)])
print("Update checks passed: permissions, references, signatures, pinned start and rollback")
