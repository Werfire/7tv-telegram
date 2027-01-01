# 7tv-telegram
A Telegram bot that gives you 7TV Emotes

## Using the bot:

Start by typing `@s7ntvbot` in any chat. You can specify optional number for limit as prefix and then optional @CHANNEL_NAME to search emotes from some channel with its aliases. You can also make search exact match and case-sensitive by quoting emote name (case-insensitive available with single quotes) and/or add caption to sent emote with emote name by prefixing search with '*'. Non-ASCII (e.g. cyrillic) emote names will also work.

Example with all the features: `@s7ntvbot 67 @melharucos *"melHi"`

The line above the results shows which of these filters are on.

Send `/shortcuts` to the bot to give channels your own short names, e.g. `@mel` for `@melharucos`, or to put up to 10 channels in one group, e.g. `@team`. The bot warns you if the name belongs to a real channel, because the shortcut is used instead of it.

Typing only the bot's name shows [an animated guide](assets/guide/guide.mp4). Send `/hideguide` to the bot to hide it there and `/showguide` to bring it back. The line above it opens the full guide, which `/guide` also sends.

## Configuration

Environment variables:

| Name | Description |
| --- | --- |
| `TOKEN` | Bot token |
| `LISTEN_ADDR` | Address for the webhook server, e.g. `:8080` |
| `PUBLIC_URL` | Public HTTPS URL of the webhook. The guide is also served there, at `/guide`, so a reverse proxy must pass all paths to the bot |
| `ADMIN_SECRET` | Optional. Random string of at least 16 characters, e.g. from `openssl rand -hex 16`. Anyone who sends it to the bot becomes an admin. Usage is recorded only if this is set. The guide also needs an admin, or somebody who sends `/guide`, to be uploaded to Telegram before it appears in inline mode |
| `DB_PATH` | Optional. SQLite database with settings and stats, `stats.db` by default (`/data/stats.db` in Docker) |
| `TZ` | Optional. Time zone for stats, e.g. `Europe/Berlin` |

To run with Docker Compose, put `TOKEN`, `PUBLIC_URL` and `ADMIN_SECRET` in a `.env` file and run `docker compose up -d --build`. The bot listens on port 8080 (set `PORT` to change it), and the database is kept in the `bot-data` volume. `docker compose down -v` deletes it.

If you deploy another way, mount persistent storage at `/data`, e.g. `docker run -v bot-data:/data ...`.

### Admin

To record sent emotes, enable inline feedback: send `/setinlinefeedback` to [@BotFather](https://t.me/BotFather) and choose Enabled.

To become an admin, send the value of `ADMIN_SECRET` to the bot in a private chat. The bot deletes that message and tells the other admins about you. There can be several admins, each with their own notification settings. To remove all of them, change `ADMIN_SECRET` and restart the bot.

Admins can send these commands to the bot in a private chat:

* `/stats`, `/searches`, `/sent` - totals and lists, with filters by user, date and search parameters, e.g. `/searches @someone 7d channel:xqc`. A minus excludes users and channels, e.g. `/stats -@someone -channel:xqc`. Searches with a user's shortcut are recorded with the real channel, and the ones in a group with all of its channels, like `xqc+lirik`. Filters can also be changed with the buttons under the reply
* `/users` - everyone who used the bot
* `/settings` - buttons to toggle notifications, same as `/notify_searches`, `/notify_sent` and `/notify_new_users`
* `/logout` - stop being an admin
* `/help` - all commands and filters

Telegram does not tell bots which chat an emote was sent to.

## Development

The guide is drawn by [guide.html](assets/guide/guide.html). Run `node assets/guide/render.mjs preview` to see it in a browser, and `node assets/guide/render.mjs` after changing it to update the video that is built into the bot. It needs Node.js 22+, ffmpeg and Chrome. The emotes in it are from 7TV and belong to their authors.

Uses:

* [tucnak/telebot](https://github.com/tucnak/telebot)
* [hasura/go-graphql-client](https://github.com/hasura/go-graphql-client)
