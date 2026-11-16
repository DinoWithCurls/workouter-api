# Deploying the API

One small VM: the API as a Go binary under systemd, PostgreSQL 17 on the same machine, and
Tailscale Funnel as the only way in (HTTPS, no open inbound port). No Docker. Written for an
Oracle Always Free Ampere A1 VM on Ubuntu 24.04; it runs unchanged on any Ubuntu 24.04 VM
(`ARCH=amd64` for an x86 one).

| file | runs on | what it does |
|---|---|---|
| `setup.sh` | VM, once | swap, PostgreSQL 17, the `workouter` user and database, `/etc/workouter-api.env` |
| `release.sh` | Mac, CI | builds a commit into a directory: three binaries, the rules, these files |
| `ship.sh` | Mac | `release.sh`, then copies it to the VM and runs `install.sh` there |
| `install.sh` | VM | installs a release, migrates, restarts, checks `/healthz`, rolls back if it fails |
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
scp deploy/setup.sh workouter-vm:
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
