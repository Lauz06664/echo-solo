# echo-solo

**An Echo Dot 2 as an AI voice assistant, all by itself: no Home Assistant, no server, no Raspberry Pi.**

[Deutsche Anleitung](README.de.md)

echo-solo is a small add-on for [echo-dot-assist](https://github.com/Gamer92000/echo-dot-assist). That project frees the
Echo from Amazon and turns it into a voice satellite for Home Assistant. echo-solo runs next to it, on the Echo, and takes
Home Assistant's place: it sends your question to [OpenRouter](https://openrouter.ai) and plays the answer.

```text
"Alexa, how many legs does a spider have?"
   └─ on the Echo: wake word, microphones, end of the question   (echo-dot-assist + echo-solo)
      └─ OpenRouter: speech to text → AI model → text to speech
         └─ on the Echo: the spoken answer
```

> [!CAUTION]
> **At your own risk.** The code was written by an AI (Claude) together with the author, has had no independent review, and
> has been tried on **one** Echo Dot 2. echo-dot-assist needs an unlocked and rooted Echo, and unlocking can break it for good.

> [!NOTE]
> **It speaks German.** The instructions to the AI, the settings page and the scripts are German only so far. Help with
> other languages is welcome.

## What it can do

- answer questions and follow-ups (it remembers a conversation for 5 minutes)
- timers up to 24 hours, by voice
- tell the time and date
- let you pick the three models and the voice **in the browser**, with a "listen" button
- step aside on its own while Home Assistant is connected

It has **no** internet search (no weather, no news), does not control smart home devices, and does not play music on request.

<img src="bilder/einstellungsseite.jpg" alt="The settings page on a phone: one card each for listening, answering and speaking, with a drop-down list of models, and a save button" width="280">

## What you need

- an **Echo Dot 2nd gen** (RS03QR, "biscuit") with [echo-dot-assist](https://github.com/Gamer92000/echo-dot-assist) installed
- a Windows PC, a micro-USB **data** cable, and adb (`winget install Google.PlatformTools`)
- an [OpenRouter](https://openrouter.ai) API key. **Set a spending limit on it**: it is stored on the Echo

## Install

1. **Switch on the Echo's clock.** On echo-dot-assist's own page, `http://<echo-address>:28931`, turn on
   **System › Time › Time from the internet**. It is off by default. The Echo has no battery for its clock, and without the
   right time no secure connection works.
2. Download the ZIP from this project's **Releases** and unpack it. (Or build it yourself: install [Go](https://go.dev/dl) and
   run `bauen.ps1`.)
3. Plug the Echo into the PC and run, in the unpacked folder:

   ```powershell
   powershell -ExecutionPolicy Bypass -File .\installieren.ps1
   ```

   It asks for the key and for a password for the settings page, tries both the key and the models from the PC, and only then
   changes anything on the Echo.
4. If the Echo is in Home Assistant, disable it there. About 90 seconds after power-on, echo-solo answers.

Change models and voice at `http://<echo-address>:28790`. Any user name will do. Saving runs one real question first, and
settings that fail are not kept.

**Remove it** with `entfernen.ps1`. That also deletes the key from the Echo.

## Costs

Everything goes through your OpenRouter key. With the default models a short question costs roughly a third of a US cent
(estimate from list prices in December 2026). Most of it is the voice, so long answers cost more. **Listen** and **Save** on
the settings page make real requests too.

## Privacy and security

- **After the wake word, the recording of your question goes to OpenRouter** and from there to the companies whose models you
  chose. Before the wake word nothing is sent.
- The key is stored on the Echo in a file that only echo-solo and root can read. The settings page never shows it.
- The settings page answers only devices on your own network and turns away requests from other websites. It uses plain HTTP,
  so the password crosses your network unencrypted. Choose one you use nowhere else. Never forward the port to the internet.
- Questions and answers are not logged unless you start it with `-v`.
- If Home Assistant never gave the Echo an encryption key, echo-dot-assist's port 26053 accepts unencrypted connections from
  your network. That is how echo-dot-assist works, not something echo-solo changes.

## Tested, and not

| | |
|---|---|
| Spoken questions, start without Home Assistant | tried on one Echo Dot 2 |
| Handing over to Home Assistant when it returns | seen in the log, but not checked that Home Assistant answers afterwards. If it does not, restart the Echo |
| Follow-up questions | automated tests with a simulated Echo |
| Settings page: choosing, listening, saving | tried on the same Echo |
| The settings page's **password** | automated tests only, not yet on an Echo |
| Timers by voice | automated tests with a simulated Echo |
| An Echo that was **never** added to Home Assistant | should work according to echo-dot-assist's source, not tried |
| Phone hotspot and power bank | not tried |
| Other Echo models | not supported, the installer refuses them |

## How it works

echo-dot-assist's daemon `hassmic` offers the ESPHome API, normally used by Home Assistant. echo-solo connects to it from
inside the Echo and registers as the voice assistant. It finds the end of a question by the pause after it. `hassmic` accepts
one assistant only, so when Home Assistant returns, echo-solo unregisters and restarts `hassmic`.

It is one Go program of about 8 MB, using about 13 MB of memory. It lives in `/data/local/echo-solo` and is started by a single
line in echo-dot-assist's `hassmic.conf`.

`go test ./...` runs the tests, without an Echo and without a key.

## Similar projects

- [cortecho](https://github.com/aformusatii/cortecho): also without Home Assistant, runs in Docker on another machine
- [echo-hermes-bridge](https://github.com/Naod6473/echo-hermes-bridge): the same idea for the Hermes agent, on another machine
- [openDot](https://github.com/qsmtco/openDot): also runs on the Echo alone, and replaces its whole system

## Thanks and licence

Without [echo-dot-assist](https://github.com/Gamer92000/echo-dot-assist) and the unlocking work of
[R0rt1z2](https://github.com/R0rt1z2) none of this would be possible.

[MIT](LICENSE). Licences of the libraries used: [THIRD-PARTY.txt](THIRD-PARTY.txt). Not affiliated with Amazon, OpenRouter,
Home Assistant or echo-dot-assist. Echo and Alexa are trademarks of Amazon.
