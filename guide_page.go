package main

import (
	"crypto/sha256"
	"fmt"
	"regexp"
	"strings"
)

const (
	guidePagePath  = "/guide"
	guideVideoPath = "/guide.mp4"
)

var botCommand = regexp.MustCompile(`([\s>])/(shortcuts|guide|hideguide|showguide)\b`)

// guidePage returns the guide as a web page, which Telegram opens over the chat.
func guidePage(bot string) string {
	body := strings.Replace(guideDocument(bot), guideVideoTag, fmt.Sprintf(
		`<video src="guide.mp4?v=%.8x" width="%d" height="%d" autoplay muted loop playsinline controls></video>`,
		sha256.Sum256(guideVideo), guideWidth, guideHeight), 1)
	body = botCommand.ReplaceAllString(body, `$1<a href="https://t.me/`+bot+`?start=$2">/$2</a>`)
	return strings.NewReplacer("TITLE", "How to use @"+bot, "BODY", body).Replace(guidePageTemplate)
}

const guidePageTemplate = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>TITLE</title>
<style>
  :root { color-scheme: dark; --bg: #0b0d12; --text: #f3f4f6; --dim: #9aa0ab; --line: #ffffff1f; --soft: #ffffff0d; --accent: #7db0ff; }
  * { box-sizing: border-box; }
  body { margin: 0; background: var(--bg); color: var(--text); font: 16px/1.5 system-ui, "Segoe UI", Roboto, sans-serif; }
  main { max-width: 760px; margin: 0 auto; padding: 20px 16px 40px; }
  h1 { margin: 0 0 6px; font-size: 26px; line-height: 1.2; letter-spacing: -.5px; }
  h1 + p { margin-top: 0; color: var(--dim); }
  h2 { margin: 32px 0 8px; font-size: 19px; }
  video { display: block; width: calc(100% + 32px); height: auto; margin: 16px -16px; background: #050608; }
  a { color: var(--accent); text-decoration: none; }
  code, pre { font-family: ui-monospace, "Cascadia Mono", Consolas, monospace; font-size: .92em; color: var(--accent); overflow-wrap: anywhere; }
  pre { margin: 12px 0; padding: 12px; border-radius: 10px; background: var(--soft); white-space: pre-wrap; }
  ol, ul { padding-left: 22px; }
  li { margin: 4px 0; }
  table { width: 100%; border-collapse: collapse; }
  th { color: var(--dim); font-weight: 500; font-size: 14px; }
  th, td { padding: 9px 8px 9px 0; border-bottom: 1px solid var(--line); text-align: left; vertical-align: top; }
  @media (min-width: 760px) { video { width: 100%; margin: 16px 0; border-radius: 12px; } }
</style>
<script>
  // Talks to the Telegram app without its script from telegram.org: the page would be
  // blank until that loads, which takes long where the site is slow or blocked.
  // See https://core.telegram.org/api/web-events
  const inApp = !!window.TelegramWebviewProxy || window.parent !== window;
  const post = (eventType, eventData = {}) => {
    if (window.TelegramWebviewProxy) window.TelegramWebviewProxy.postEvent(eventType, JSON.stringify(eventData));
    else if (inApp) window.parent.postMessage(JSON.stringify({ eventType, eventData }), '*');
  };
  post('web_app_ready');
  post('web_app_expand');
  post('web_app_set_header_color', { color: '#0b0d12' });
  post('web_app_set_background_color', { color: '#0b0d12' });
</script>
</head>
<body>
<main>
BODY
</main>
<script>
  if (inApp) document.addEventListener('click', (e) => {
    const link = e.target.closest('a');
    if (!link) return;
    e.preventDefault();
    post('web_app_open_tg_link', { path_full: link.pathname + link.search });
  });
</script>
</body>
</html>
`
