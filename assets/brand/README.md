# Dimugo's look

![Dimugo](header.png)

Dimugo is a small robot with a record for each eye. Its head and antenna make
the **d** of its name, and the light on the antenna shows what it is doing.

## Files

| File | Use it for |
|---|---|
| `avatar.png` | The bot's picture on Discord |
| `banner.png` | The bot's profile banner on Discord |
| `header.png` | The top of a page |
| `social.png` | The preview when the repository is shared |
| `logo.svg`, `logo.png` | The name, on dark backgrounds or Lagoon |
| `logo-on-light.svg`, `logo-on-light.png` | The name, on light backgrounds |
| `logo-one-color.svg` | Printing in a single color |
| `robot.svg`, `robot.png`, `robot-on-light.svg` | The whole robot |
| `icon.svg` | The avatar at any size from 32 pixels |
| `icon-small.svg` | Below 32 pixels, where the details would blur |

Prefer the `.svg` files where you can. They stay sharp at every size.

## Moods

| | | |
|:-:|:-:|:-:|
| ![](moods/playing.png) | ![](moods/paused.png) | ![](moods/searching.png) |
| Playing | Paused | Searching |
| ![](moods/added.png) | ![](moods/asleep.png) | ![](moods/failed.png) |
| Song added | Nothing playing | Song failed |

The bot shows four of them in its messages: searching, song added, nothing
playing and song failed. Its copies are in `internal/discord/icons`,
and `branding = false` in the bot's settings turns them off.

## Colors

| Name | Hex | Where |
|---|---|---|
| Lagoon | `#009C98` | Backgrounds, and the bot's messages |
| Mint | `#F1FFF7` | The robot and the name |
| Deep | `#05302F` | The records and other dark details |
| Coral | `#FF6A45` | Record labels, and the light when a song fails |
| Lamp | `#FFD84D` | The light when it is on. Use it sparingly |

Pictures with text use [Quicksand](https://fonts.google.com/specimen/Quicksand)
Bold. The name itself is drawn, not typed.

## Using the logo

- Leave space around it, at least as wide as the letter "o".
- Don't stretch it, tilt it, recolor it or add effects.
- Write the name as "Dimugo" in text. Only the logo is all lowercase.

## How Dimugo talks

Short, friendly and clear. It says what happened and what to do next, and lets
its face do the joking.

- "The queue is empty. Add a song with `/play`."
- "Nothing has been played yet."
