# Advertisement monitoring

Watches ss.com (cars, flats), rrr.lt (used car parts) and pinned product pages, and sends new matching ads and price drops to Discord or Telegram.
Details: [docs/PROJECT_NOTES.md](docs/PROJECT_NOTES.md). Plans: [docs/ROADMAP.md](docs/ROADMAP.md).

## Run

Needs Docker, `make`, `openssl`.

```sh
make env    # creates .env; then set DISCORD_BOT_TOKEN and/or TELEGRAM_BOT_TOKEN
make up     # start everything
make logs   # make down stops it
```

Dead letters: `make dlq TOPIC=listings.new` lists them, `make dlq-replay TOPIC=listings.new` resends them.

Deploying to a server: [deploy/README.md](deploy/README.md) (k3s, dashboard public via Cloudflare Tunnel).

## Discord bot

1. https://discord.com/developers/applications → New Application → Bot → Reset Token → `DISCORD_BOT_TOKEN`.
2. OAuth2 → URL Generator: scopes `bot`, `applications.commands`; permissions View Channels, Send Messages,
   Embed Links. Open the URL to add the bot.

Optional: extra admins in `ADMIN_USERS`, `DISCORD_GUILD_ID` to register commands on one server only.

## Telegram bot

Message @BotFather → `/newbot` → token into `TELEGRAM_BOT_TOKEN`. It works in private chats; options are written
`key=value`: `/watch cars name=Parents make=Skoda, Toyota price_max=7000`. `/help` lists the commands.

`/link` gives a code; `/link CODE` on the other app joins both accounts (shared searches, watches, dashboard).

## Commands

- `/watch cars name:Parents make:Skoda, Toyota price_max:7000 channel:#monitoring`
- `/watch flats name:Rent region:Rīga deal:Izīrē rooms_min:2`
- `/edit cars name:Parents price_max:9000 clear:model`
- `/searches`, `/unwatch`, `/matches`, `/dashboard` (login link), `/link`, `/language lv|en` (alert language, Latvian by default; also in the dashboard's preferences)
- Admins: `/setup status-channel`, `/setup status-off`, `/setup show`

Alerts go to your DMs, or to `channel:`.

## Dashboard

http://127.0.0.1:8080, log in with `/dashboard`. Price watches: **Price watches → New watch**, paste a product
page, click the price, pick a rule.

## Claude connector
Ask Claude for a car, on the phone too: "a diesel 4x4 wagon under 8000 € that has been on sale for months". The site is
a connector itself (an MCP server) at `<PUBLIC_URL>/mcp`: on claude.ai, open Connectors, Add → Add custom connector,
that address, no sign-in. It then works in Claude's phone and desktop apps as well. In Claude Code:
`claude mcp add --transport http cars <PUBLIC_URL>/mcp`.

It tells what the gem finder shows guests, from the database: it never asks ss.com, and changes nothing. If Claude
cannot connect, see the Cloudflare note in [deploy/README.md](deploy/README.md).

## Monitoring

- Prometheus: http://127.0.0.1:9090
- Grafana: http://127.0.0.1:3000, user `admin`, password `GRAFANA_ADMIN_PASSWORD` from `.env`. Dashboards for the
  pipeline, price watches, API & bot, containers, Postgres & Kafka.
- Alerts: set `GRAFANA_DISCORD_WEBHOOK_URL` in `.env` (a Discord channel webhook) and `make up`. Without it they show
  in Grafana only.

Rules, thresholds and how to change dashboards: [docs/PROJECT_NOTES.md](docs/PROJECT_NOTES.md#alerting).
