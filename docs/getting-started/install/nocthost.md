# NoctHost Cloud Installation Notes

[NoctHost](https://nocthost.com) provides hourly Linux KVM VPS instances on [NoctHost Cloud](https://nocthost.com/nocthost-cloud) (AMD EPYC NVMe nodes in Amsterdam and Frankfurt under AS218109) as well as multi-cloud regions from a single account and API. Dokku runs cleanly on a fresh Ubuntu 24.04 LTS instance with at least 1 GB of RAM (2 GB or more recommended for building applications).

## 1. Provision an Ubuntu 24.04 VPS

You can create a server either from the web dashboard or via the REST API.

### Option A: Web dashboard

1. Sign in to [NoctHost](https://nocthost.com) and click **Create Server**.
2. Choose **NoctHost Cloud** (Amsterdam or Frankfurt) or another region.
3. Select a plan with at least 2 GB RAM (for example `nh-small`: 2 vCPU, 2 GB RAM, 40 GB NVMe).
4. Choose **Ubuntu 24.04 LTS** as the operating system.
5. Attach your SSH public key under **SSH Keys** so you can log in as `root` without a password.
6. Click **Deploy** and copy the assigned public IPv4 address once the server status changes to `RUNNING`.

### Option B: Cloud-init / CLI provisioning

If you automate provisioning with the [NoctHost API](https://nocthost.com/docs/api) or Terraform provider, pass your SSH public key and select an Ubuntu 24.04 LTS image. Wait until port 22 accepts SSH connections before running the Dokku bootstrap script.

## 2. Install Dokku

SSH into your server as `root`:

```shell
ssh root@$SERVER_IP
```

Download and run the official Dokku bootstrap script:

```shell
wget -NP . https://dokku.com/install/v0.38.34/bootstrap.sh
sudo DOKKU_TAG=v0.38.34 bash bootstrap.sh
```

The installation takes 5 to 10 minutes depending on instance size.

## 3. Configure SSH keys and global domain

The bootstrap script imports keys from `/root/.ssh/authorized_keys` automatically if present. To add an additional SSH key and set your global domain:

```shell
# add an SSH public key to the dokku user
cat ~/.ssh/authorized_keys | sudo dokku ssh-keys:add admin

# point an A record (and optional wildcard *.dokku.me) at $SERVER_IP first
sudo dokku domains:set-global dokku.me
```

If you are using the UFW firewall, allow SSH, HTTP, and HTTPS traffic:

```shell
sudo ufw allow 22/tcp
sudo ufw allow 80/tcp
sudo ufw allow 443/tcp
sudo ufw enable
```

You can now follow the [application deployment guide](/docs/deployment/application-deployment.md) to push your first app.
