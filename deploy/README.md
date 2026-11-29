# Deploying the API

One small VM: the API as a Go binary under systemd, PostgreSQL 17 on the same machine, and
Tailscale Funnel as the only way in (HTTPS, no open inbound port). No Docker. Written for an
Oracle Always Free Ampere A1 VM on Ubuntu 24.04; it runs unchanged on any Ubuntu 24.04 VM
(`ARCH=amd64` for an x86 one).

| file | runs on | what it does |
|---|---|---|
| `setup.sh` | VM, once | swap, PostgreSQL 17, the `workouter` user and database, `/etc/workouter-api.env`, CI's locked account |
| `release.sh` | Mac, CI | builds a commit into a directory: three binaries, the rules, these files |
| `ship.sh` | Mac | `release.sh`, then copies it to the VM and runs `install.sh` there |
| `install.sh` | VM | installs a release, migrates, restarts, checks `/healthz`, rolls back if it fails |
| `receive.sh` | VM | the login shell of `workouter-deploy`, CI's account: takes a release on stdin and nothing else |
| `install-release.sh` | VM | what `receive.sh` runs as root through sudo: checks a release again and runs `install.sh` |
| `workouter-api.service` | VM | the API on 127.0.0.1:8080, read-only to the disk |
| `workouter-backup.timer` | VM | a nightly `pg_dump` (`backup.sh`), 14 days kept |
| `wctl` | VM | `cmd/token` and `cmd/dbmigrate` as the service runs them |

## 1. The VM

Create an instance: shape `VM.Standard.A1.Flex`, image Canonical Ubuntu 24.04 (aarch64), a
public IP for SSH, your SSH public key. Then, on the Mac, give it a name in `~/.ssh/config`:

```
Host workouter-vm
  HostName <the VM's public IP>
  User ubuntu
```

## 2. Set it up (VM)

```sh
scp deploy/setup.sh deploy/receive.sh deploy/install-release.sh workouter-vm:
ssh workouter-vm 'sudo bash setup.sh'
```

Fill in the two keys (`sudo nano /etc/workouter-api.env`):

- `GROQ_API_KEY`: from console.groq.com.
- `WORKOUTER_APP_KEY`: `go run ./cmd/token -key` on the Mac prints a fresh one. The same value
  goes into the app's build (below). It is shared by every copy of the app; the phone's
  device ID is what identifies it.

## 3. Tailscale Funnel (VM)

```sh
curl -fsSL https://tailscale.com/install.sh | sh
sudo tailscale up                 # prints a login link
sudo tailscale funnel --bg 8080   # the first time, prints a link to allow HTTPS and Funnel
tailscale funnel status           # the public URL: https://<machine>.<tailnet>.ts.net
```

## 4. The data (once, before the first ship)

A dump of a local database, restored into the VM's. On the Mac:

```sh
U=$(docker exec workouter-db printenv POSTGRES_USER)
docker exec workouter-db pg_dump -Fc -U "$U" -d <database> > /tmp/workouter.dump
scp /tmp/workouter.dump workouter-vm:/tmp/ && rm /tmp/workouter.dump
ssh workouter-vm 'sudo -u postgres pg_restore --clean --if-exists --no-owner --role=workouter -d workouter /tmp/workouter.dump; rm /tmp/workouter.dump'
```

## 5. Ship (Mac, from the repo, on a commit)

```sh
deploy/ship.sh workouter-vm
```

It builds, copies, runs the migrations, restarts the service and waits for `/healthz`. Run it
again for every release. The release it replaces is kept in `/opt/workouter-api/previous`: if the
new one's migration fails or it is not healthy within 20 seconds, `install.sh` prints the service's log, puts the previous
one back, says `install: <new> failed; rolled back to <old>` and exits 1, so `ship.sh` fails. To go
back further, check out the older commit and ship it. Migrations are not undone; they only add,
so an older binary runs on a newer schema.

CI runs `release.sh` and `install.sh` on a fresh Ubuntu 24.04 VM for every PR, including a broken
release and its rollback, so a change to this folder is tested before it reaches the real VM.

Then: `ssh workouter-vm sudo wctl token -list`. Revoke any live token the restored data carried
(`sudo wctl token -revoke <name>`): while one is live, no phone can enrol.

## Shipping from GitHub

A push to `main` that passes `check`, `test` and `deploy` ships itself: the `ship` job in
`.github/workflows/ci.yml` builds the release and sends it to the VM over Tailscale SSH.
`deploy/ship.sh` from the Mac stays as the fallback. The job is skipped, not red, until
`TS_CLIENT_ID` is set.

The one-time steps, in order:

1. Tailscale admin, access controls: tags `tag:ci` and `tag:workouter`, both in `tagOwners`
   with you as the owner.
   A tagged node is no longer a member, so if `nodeAttrs` gives `funnel` to
   `autogroup:member` only, add `tag:workouter` to that target, or Funnel stops.
2. A grant: `tag:ci` to `tag:workouter` on `tcp:22` only.
   The default policy's allow-all rule (`src` `*`) covers tagged nodes too, so CI would reach
   every device: narrow its `src` to `autogroup:member`.
3. An `ssh` rule: `src` `tag:ci`, `dst` `tag:workouter`, `users` `["workouter-deploy"]`,
   `action` `accept`.
4. A federated identity (workload identity) for GitHub: issuer GitHub, scope `auth_keys`
   (write), tag `tag:ci`, and subject `<prefix>:ref:refs/heads/main`, where `<prefix>` is what
   `gh api repos/<owner>/<repo>/actions/oidc/customization/sub --jq .sub_claim_prefix` prints
   (with immutable subjects it carries the owner's and repository's IDs; a mismatch is a 403
   at `tailscale up`). It gives a client ID and an audience.
5. Machines, the VM's menu, Edit ACL tags: add `tag:workouter`. Then on the VM:
   `sudo tailscale set --ssh`, and run `setup.sh` again (step 2 above) to create the account.
6. GitHub, the repository's Actions variables: `TS_CLIENT_ID` and `TS_AUDIENCE` (identifiers,
   not credentials), `VM_HOST` (default `workouter-vm`) and `VM_ARCH` (default `amd64`, Oracle's
   E2 Micro; `arm64` for its A1). Optionally the Actions secret `API_URL` (the Funnel URL, for a
   health check from outside): a secret only so that the public run logs mask it.

What the guards are, and what they are not. The job runs only on a push to `main`, after the
other three jobs; only it has `id-token: write`, and Tailscale's side accepts the identity
only from `main` of this repository; the actions and the Tailscale client are pinned. On the
VM, CI is `workouter-deploy`, whose login shell is `receive.sh`: it ignores the command CI
sends, takes one gzipped tar, refuses anything that is not exactly the files `release.sh`
writes, and hands it to `install-release.sh`, the only thing sudo lets that account run.
So CI cannot get a shell or read a file on the VM. But a release is installed as root: whoever
can make a run on `main` produce a release controls the VM. The guards above are what limit that.

## 6. The phone

The app's build carries the URL and the key, at build time:

```sh
# workouter/.env.local (gitignored), for local builds
EXPO_PUBLIC_API_URL=https://<machine>.<tailnet>.ts.net
EXPO_PUBLIC_APP_KEY=<the same WORKOUTER_APP_KEY>
```

EAS builds take the same two as EAS environment variables. The phone's first request enrols
it: `sudo wctl token -list` shows `phone-xxxxxxxx` live. From then on any other device gets 401.
A new phone or a factory reset: revoke the old one, and the next start of the app enrols.
A revoked device stays revoked, so a lost phone cannot come back; `sudo wctl token -restore
<name>` undoes a mistaken revoke while no other device is live.

## Checks after the first ship

```sh
curl -s https://<url>/healthz                         # ok
curl -s -o /dev/null -w '%{http_code}\n' https://<url>/v1/library   # 401 without the phone's token
ssh workouter-vm 'journalctl -u workouter-api -n 20 --no-pager'     # the 401's address is the caller's, not 127.0.0.1
ssh workouter-vm 'sudo systemctl start workouter-backup && ls -l /var/backups/workouter'
```

If the address in the log is 127.0.0.1, Funnel is not passing `X-Forwarded-For` and the
per-address limiter sees every caller as one: say so before relying on it.

## Running it

- Logs: `journalctl -u workouter-api -f`.
- Restart: `sudo systemctl restart workouter-api`.
- Migrations: `sudo wctl dbmigrate -status`.
- Restore a dump: `sudo -u postgres pg_restore --clean --if-exists --no-owner --role=workouter -d workouter <file>`,
  then restart the service.
- A copy off the VM: install rclone, configure a remote as the `postgres` user, and put
  `WORKOUTER_BACKUP_REMOTE=<remote>:<path>` in `/etc/workouter-backup.env`. Until then the
  dumps live only on the VM.
