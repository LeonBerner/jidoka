// Records the video of the public site: the built web app, with the sample job of story.js.
import { spawn } from "node:child_process";
import { once } from "node:events";
import { existsSync, readFileSync, writeFileSync } from "node:fs";
import { extname } from "node:path";
import { fileURLToPath } from "node:url";
import { chromium } from "@playwright/test";
import { isStream, now } from "../fixtures.js";
import { afterApproval, answer, gateAt, jobId } from "./story.js";

const size = { width: 1024, height: 768 };
const deviceScaleFactor = 1.875;
const framesPerSecond = 25;
const origin = "http://localhost";

const folder = new URL("../../../../../site/src/assets/video/", import.meta.url);
const captions = JSON.parse(readFileSync(new URL("captions.json", folder), "utf8"));
const stage = {
  "/stage/": ["text/html", new URL("./stage.html", import.meta.url)],
  "/stage/tokens.css": ["text/css", new URL("../../../../../docs/design-system/tokens.css", import.meta.url)],
  "/stage/geist.woff2": ["font/woff2", new URL("../../node_modules/@fontsource-variable/geist/files/geist-latin-wght-normal.woff2", import.meta.url)],
};

const dist = new URL("../../dist/", import.meta.url);
const types = { ".html": "text/html", ".js": "text/javascript", ".css": "text/css", ".svg": "image/svg+xml", ".woff2": "font/woff2" };

const envelope = (flag, message) => {
  const body = Buffer.from(JSON.stringify(message));
  const head = Buffer.alloc(5);
  head.writeUInt8(flag);
  head.writeUInt32BE(body.length, 1);
  return Buffer.concat([head, body]);
};
// The end of the stream makes the web app open it again after a second, so it reads the job once a second.
const changedOnce = Buffer.concat([envelope(0, {}), envelope(2, {})]);

const browser = await chromium.launch();
try {
  await Promise.all(["light", "dark"].map(record));
} finally {
  await browser.close();
}

async function record(theme) {
  const page = await browser.newPage({ viewport: size, deviceScaleFactor, colorScheme: theme, locale: "en-US", timezoneId: "UTC" });
  page.setDefaultTimeout(5000);
  const film = await openFilm(page, theme);
  await play(film);
  await film.end();
}

async function play(film) {
  const { app } = film;
  const row = app.locator(`[data-job-row="${jobId}"] [data-job-title]`);
  const approve = app.getByRole("button", { name: "Approve", exact: true });

  await film.caption(captions.label);
  await film.run({ until: 1, seconds: 1.2 });
  await row.waitFor();
  await film.hold(1);
  await film.point(row, 0.8);
  await film.click(row);
  await app.locator("[data-job-page]").waitFor();

  await film.caption(captions.steps);
  await film.run({ until: 16, seconds: 2 });
  await film.run({ until: gateAt - 42, seconds: 5.5 });
  await film.run({ until: gateAt + 1, seconds: 1.8 });
  await approve.waitFor();

  await film.caption(captions.gate);
  await film.hold(3.2);
  film.poster();
  await film.caption(captions.approve);
  await film.hold(2.2);
  await film.point(approve, 0.8);
  await film.click(approve);
  const { judged, merged } = afterApproval(film.approvedAt());

  await film.caption(captions.resume);
  await film.run({ until: judged, seconds: 3 });
  await film.run({ until: merged - 85, seconds: 2.5 });
  await film.caption(captions.merge);
  await film.run({ until: merged + 1, seconds: 1 });
  await app.getByText("Merged by").waitFor();
  await film.hold(2.8);
}

async function openFilm(page, theme) {
  let time = -1;
  let approvedAt = Infinity;
  let pending = 0;
  let shown = 0;
  let last;
  let pointer = { x: size.width * 0.7, y: size.height * 0.8 };

  await page.clock.install({ time: new Date(Date.parse(now) + time * 1000) });
  await page.clock.pauseAt(new Date(Date.parse(now) + time * 1000));
  await page.route("**/*", async (route) => {
    const request = route.request();
    const { pathname } = new URL(request.url());
    if (!pathname.startsWith("/api/")) {
      const [contentType, file] = stage[pathname] ?? [types[extname(pathname) || ".html"], new URL(`.${pathname === "/" ? "/index.html" : pathname}`, dist)];
      await route.fulfill(existsSync(file) ? { contentType, body: readFileSync(file) } : { status: 404 });
      return;
    }
    pending += 1;
    try {
      if (isStream(pathname)) {
        await route.fulfill({ contentType: "application/connect+json", body: changedOnce });
        return;
      }
      if (pathname.endsWith("/ApproveGate")) approvedAt = time;
      const { status, body } = answer(time, approvedAt, request.method(), request.url(), request.postData());
      await route.fulfill({ status, contentType: "application/json", body: JSON.stringify(body) });
    } finally {
      pending -= 1;
    }
  });

  await page.goto(`${origin}/stage/`);
  await page.locator("html").evaluate((html, value) => { html.dataset.theme = value; }, theme);
  const app = page.frameLocator("iframe");
  for (let tries = 0; tries < 50 && !(await app.locator("[data-jobs-list]").isVisible()); tries += 1) await advance(10);
  await app.getByRole("button", { name: "sidebar" }).click();

  const encoder = encode(fileURLToPath(new URL(`job-${theme}.mp4`, folder)));

  async function settle() {
    for (let quiet = 0; quiet < 3; quiet = pending ? 0 : quiet + 1) await page.waitForTimeout(3);
  }

  async function advance(milliseconds) {
    // An answer shows only after a timer of its own, so the clock needs small steps after the large one.
    for (const step of [milliseconds - 3, 1, 1, 1]) {
      time += step / 1000;
      await page.clock.runFor(Math.round(step));
      await settle();
    }
  }

  async function movePointer() {
    await page.locator("#pointer").evaluate((element, { x, y }) => { element.style.transform = `translate(${x}px, ${y}px)`; }, pointer);
  }

  const showPointer = (visible) => page.locator("#pointer").evaluate((element, value) => { element.style.visibility = value ? "visible" : "hidden"; }, visible);

  async function write(frame) {
    last = frame;
    shown += 1;
    if (!encoder.stdin.write(frame)) await once(encoder.stdin, "drain");
  }

  async function shoot() {
    for (const frame of page.frames()) {
      await frame.evaluate((milliseconds) => {
        for (const animation of document.getAnimations()) {
          if (animation.effect.getComputedTiming().iterations !== Infinity) {
            animation.finish();
            continue;
          }
          animation.pause();
          animation.currentTime = milliseconds;
        }
      }, (shown * 1000) / framesPerSecond);
    }
    await write(await page.screenshot({ scale: "device" }));
  }

  const frames = (seconds) => Math.round(seconds * framesPerSecond);
  const ease = (part) => part * part * (3 - 2 * part);

  return {
    app,
    caption: (text) => page.locator("#caption").evaluate((element, value) => { element.textContent = value; }, text),
    async run({ until, seconds }) {
      const count = frames(seconds);
      const step = ((until - time) * 1000) / count;
      for (let frame = 0; frame < count; frame += 1) {
        await advance(step);
        await shoot();
      }
    },
    async hold(seconds) {
      await shoot();
      for (let frame = 1; frame < frames(seconds); frame += 1) await write(last);
    },
    async point(target, seconds) {
      const box = await target.boundingBox();
      const from = pointer;
      await showPointer(true);
      const to = { x: box.x + Math.min(box.width / 2, 260), y: box.y + box.height / 2 };
      const count = frames(seconds);
      for (let frame = 1; frame <= count; frame += 1) {
        const part = ease(frame / count);
        pointer = { x: from.x + (to.x - from.x) * part, y: from.y + (to.y - from.y) * part };
        await movePointer();
        await shoot();
      }
    },
    async click(target) {
      await target.click();
      await showPointer(false);
      await advance(200);
    },
    poster: () => writeFileSync(new URL(`job-${theme}.png`, folder), last),
    approvedAt: () => approvedAt,
    async end() {
      encoder.stdin.end();
      const [code] = await once(encoder, "exit");
      if (code !== 0) throw new Error(`ffmpeg stopped with exit code ${code}`);
      console.log(`${theme}: ${(shown / framesPerSecond).toFixed(1)} seconds`);
    },
  };
}

function encode(file) {
  const input = ["-f", "image2pipe", "-framerate", String(framesPerSecond), "-i", "-"];
  // A browser reads the colours of a large video as BT.709, and ffmpeg does not write them so by itself.
  const colour = ["-vf", "scale=out_color_matrix=bt709:out_range=tv", "-colorspace", "bt709", "-color_primaries", "bt709", "-color_trc", "bt709"];
  const output = ["-c:v", "libx264", "-crf", "24", "-pix_fmt", "yuv420p", "-movflags", "+faststart"];
  return spawn(process.env.FFMPEG ?? "ffmpeg", ["-loglevel", "error", "-y", ...input, ...colour, ...output, file], { stdio: ["pipe", "inherit", "inherit"] });
}
