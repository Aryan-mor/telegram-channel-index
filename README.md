# telegram-channel-index

Telegram bot that keeps a list of channels under a fixed set of tags.

People search and vote with the buttons on a result. People and bots can [subscribe](#subscriptions) to a tag and be messaged when a new channel arrives. The service polls Telegram, so it opens no port.

This is its own program. Other programs talk to the running bot the same way a person does. It is not part of jellyfin-telegram.

## Run

```
login    sign the checker account in once
serve    run the bot and the checker
```

Set `BOT_TOKEN`, `ADMIN_IDS` (comma separated Telegram user ids), `TG_API_ID` and `TG_API_HASH`. The session from `login` is stored in `DATA_DIR` (default `data`).

`OPEN=false` answers only admins and people added with `/allow`. `PRIVATE_LINKS=true` lets `/add` take a private invite link. The checker never joins a channel.

```
docker compose up -d
```

The image is built elsewhere and pulled. Do not build it on the server.

## Commands

```
/tags
/search <tag> [page]
/add @channel <tag> [tag...]
/tag @channel <tag>
/info @channel
/subscribe [tag]
/unsubscribe <tag>
```

Admins can also `/hide`, `/untag`, `/allow`, `/deny` and `/purge`.

## Subscriptions

`/subscribe movie` messages you each new channel under `movie`. `/subscribe` alone lists your tags, and `/unsubscribe movie` stops one. Anyone who may search may subscribe, people and bots alike. The tags are the fixed ones from `/tags`, written with or without `#`; there are no wildcards or regular expressions.

A notice looks like this, with up to 10 channels in one message:

```
new channels:
https://t.me/somechannel movie news 18300 Title text
https://t.me/+AbCdEfGhIj movie 2100 Private title
```

- Under a notice there is an `Unsubscribe <tag>` button for each followed tag it is about. Bots, which cannot press buttons, send `/unsubscribe <tag>`.
- A channel is announced once the checker has made it live, or when a live channel gets a tag you follow. Pending channels are never announced.
- You hear about a channel once, even if you follow several of its tags.
- Channels that were already under the tag when you subscribed are not sent. Use `/search` to read them.
- A private channel added by invite link is sent as that link, which `/search` shows too. A private channel whose id the checker knows is named `c/<id>`, as in search.
- Notices wait in a queue in the database, so a restart loses none. A send that fails for a passing reason is tried again. If your chat refuses the message (for example you blocked the bot), those channels are dropped and the subscription stays.
- Notices go to your private chat with the bot, also when you subscribed in a group. A person has to open that chat and press Start once.
- A subscribing bot needs bot-to-bot communication turned on in @BotFather, and so does this bot. It is reached by its `@username`.
- Subscribing counts towards the hourly search limit (`SEARCHES_PER_HOUR`).
