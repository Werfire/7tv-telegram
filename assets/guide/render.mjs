// Renders guide.html to guide.mp4: node render.mjs
// Or renders still frames to look at: node render.mjs <directory> <seconds>...
// Or serves the page to preview it in a browser: node render.mjs preview
// Needs Node.js 22+, ffmpeg, and Chrome or Edge (set CHROME to its path if it's not found).
import { spawn } from 'node:child_process';
import { existsSync, mkdtempSync, mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { createServer } from 'node:http';
import { availableParallelism, tmpdir } from 'node:os';
import { join } from 'node:path';
import { once } from 'node:events';
import { fileURLToPath } from 'node:url';

const WIDTH = 960, HEIGHT = 600, FPS = 30, SCALE = 2;
const BROWSERS = Math.max(1, Math.min(6, availableParallelism() >> 1)); // a browser takes one screenshot at a time
const BLUR_SAMPLES = 16, SHUTTER = .6; // motion blur of fast frames

// The page loads emotes, which browsers don't allow from file://.
const server = createServer((request, response) => {
  const name = decodeURIComponent(new URL(request.url, 'http://localhost').pathname).slice(1);
  if (!/^(guide\.html|emotes\/\w+\.webp)$/.test(name)) return response.writeHead(404).end();
  response.writeHead(200, { 'Content-Type': name.endsWith('html') ? 'text/html' : 'image/webp' });
  response.end(readFileSync(new URL(name, import.meta.url)));
}).listen(0, '127.0.0.1');
await once(server, 'listening');
const page = `http://127.0.0.1:${server.address().port}/guide.html`;
if (process.argv[2] === 'preview') {
  console.log(`Open ${page}, press Ctrl+C to stop`);
  await once(process, 'SIGINT');
  process.exit();
}

const chrome = [
  process.env.CHROME,
  'C:/Program Files/Google/Chrome/Application/chrome.exe',
  'C:/Program Files (x86)/Microsoft/Edge/Application/msedge.exe',
  '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
  '/usr/bin/google-chrome', '/usr/bin/chromium',
].find((path) => path && existsSync(path));
if (!chrome) throw new Error('Chrome not found, set CHROME to its path');

async function launch() {
  const profile = mkdtempSync(join(tmpdir(), 'guide-'));
  const browser = spawn(chrome, ['--headless=new', '--remote-debugging-port=0', `--user-data-dir=${profile}`,
    '--no-first-run', '--hide-scrollbars', 'about:blank'], { stdio: ['ignore', 'ignore', 'pipe'] });
  const pending = new Map();
  let socket, id = 0;
  const call = (method, params = {}, sessionId) => new Promise((resolve, reject) => {
    pending.set(++id, [resolve, reject]);
    socket.send(JSON.stringify({ id, method, params, sessionId }));
  });
  const close = async () => {
    if (browser.exitCode === null) {
      const exited = once(browser, 'exit');
      setTimeout(() => browser.kill(), 3000).unref();
      if (socket) call('Browser.close').catch(() => {});
      await exited;
    }
    rmSync(profile, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 });
  };

  try {
    const address = await new Promise((resolve, reject) => {
      let log = '';
      browser.stderr.on('data', (data) => {
        log += data;
        const match = log.match(/ws:\/\/\S+/);
        if (match) resolve(match[0]);
      });
      browser.on('exit', () => reject(new Error(log)));
    });
    socket = new WebSocket(address);
    await once(socket, 'open');
    socket.onmessage = ({ data }) => {
      const { id, result, error } = JSON.parse(data);
      if (!pending.has(id)) return;
      const [resolve, reject] = pending.get(id);
      pending.delete(id);
      error ? reject(new Error(error.message)) : resolve(result);
    };

    const { targetId } = await call('Target.createTarget', { url: `${page}#manual` });
    const { sessionId } = await call('Target.attachToTarget', { targetId, flatten: true });
    const run = async (expression) => {
      const { result, exceptionDetails } = await call('Runtime.evaluate', { expression, awaitPromise: true, returnByValue: true }, sessionId);
      if (exceptionDetails) throw new Error(exceptionDetails.exception?.description ?? exceptionDetails.text);
      return result.value;
    };
    await call('Emulation.setDeviceMetricsOverride', { width: WIDTH, height: HEIGHT, deviceScaleFactor: SCALE, mobile: false }, sessionId);
    while (!await run('document.readyState === "complete" && !!window.renderAt')) await new Promise((r) => setTimeout(r, 50));

    const capture = async (time, scale = 1) => {
      await run(`renderAt(${time})`);
      const clip = { x: 0, y: 0, width: WIDTH, height: HEIGHT, scale };
      return (await call('Page.captureScreenshot', { format: 'jpeg', quality: 96, clip, optimizeForSpeed: true }, sessionId)).data;
    };
    const shoot = async (time) => {
      const speed = await run(`speedAt(${time})`);
      if (speed < 12) return Buffer.from(await capture(time), 'base64');
      // Average several moments while the shutter is open. They don't need the extra resolution.
      const count = Math.min(BLUR_SAMPLES, Math.max(6, Math.round(speed / 8))), samples = [];
      for (let i = 0; i < count; i++) samples.push(await capture(time + i / count * SHUTTER / FPS, 1 / SCALE));
      return Buffer.from(await run(`(async () => {
        const images = await Promise.all(${JSON.stringify(samples)}.map(async (data) =>
          createImageBitmap(await (await fetch('data:image/jpeg;base64,' + data)).blob())));
        const blur = new OffscreenCanvas(${WIDTH}, ${HEIGHT}).getContext('2d', { colorType: 'float16' });
        images.forEach((image, i) => {
          blur.globalAlpha = 1 / (i + 1);
          blur.drawImage(image, 0, 0);
        });
        const large = new OffscreenCanvas(${WIDTH * SCALE}, ${HEIGHT * SCALE});
        large.getContext('2d').drawImage(blur.canvas, 0, 0, large.width, large.height);
        const bytes = new Uint8Array(await (await large.convertToBlob({ type: 'image/jpeg', quality: .96 })).arrayBuffer());
        return bytes.toBase64();
      })()`), 'base64');
    };
    return { run, shoot, close };
  } catch (error) {
    await close();
    throw error;
  }
}

const [directory, ...times] = process.argv.slice(2);
const count = directory ? Math.min(BROWSERS, times.length) : BROWSERS;
const launched = await Promise.allSettled(Array.from({ length: count }, launch));
const browsers = launched.filter((l) => l.value).map((l) => l.value);
// Calls shoot for every moment, with each browser taking the next one when it's free.
const shootAll = (moments) => {
  const shots = moments.map(() => Promise.withResolvers());
  let next = 0;
  for (const browser of browsers) (async () => {
    while (next < moments.length) {
      const i = next++;
      await browser.shoot(moments[i]).then(shots[i].resolve, shots[i].reject);
    }
  })();
  return shots.map((s) => s.promise);
};

try {
  const failed = launched.find((l) => l.reason);
  if (failed) throw failed.reason;
  if (directory) {
    mkdirSync(directory, { recursive: true });
    const shots = await Promise.all(shootAll(times.map(Number)));
    shots.forEach((shot, i) => writeFileSync(join(directory, `${times[i]}.jpg`), shot));
  } else {
    const total = Math.round(await browsers[0].run('DURATION') * FPS);
    const output = fileURLToPath(new URL('guide.mp4', import.meta.url));
    const ffmpeg = spawn('ffmpeg', ['-y', '-loglevel', 'error', '-f', 'image2pipe', '-framerate', FPS, '-c:v', 'mjpeg', '-i', '-',
      '-vf', `scale=${WIDTH}:${HEIGHT}:flags=lanczos:out_color_matrix=bt709:out_range=tv,format=yuv420p`, '-an',
      '-c:v', 'libx264', '-preset', 'veryslow', '-crf', '23', '-colorspace', 'bt709', '-color_primaries', 'bt709', '-color_trc', 'bt709',
      '-movflags', '+faststart', output], { stdio: ['pipe', 'inherit', 'inherit'] });
    const done = once(ffmpeg, 'exit');
    const shots = shootAll(Array.from({ length: total }, (_, i) => i / FPS));
    Promise.all(shots).catch(() => {}); // failures are thrown below
    try {
      for (let i = 0; i < total; i++) {
        if (!ffmpeg.stdin.write(await shots[i])) await once(ffmpeg.stdin, 'drain');
        shots[i] = null;
      }
    } finally {
      ffmpeg.stdin.end();
    }
    const [code] = await done;
    if (code) throw new Error(`ffmpeg failed with code ${code}`);
    console.log(`${output}: ${total} frames, ${(total / FPS).toFixed(1)} s`);
  }
} finally {
  await Promise.all(browsers.map((b) => b.close()));
  server.close();
  server.closeAllConnections();
}
