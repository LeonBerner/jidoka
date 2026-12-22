// Draws share-card.png and apple-touch-icon.png from the HTML files beside them. It needs Chrome.
import { fileURLToPath } from "node:url";
import puppeteer from "puppeteer-core";

const pictures = [
  { name: "share-card", width: 1200, height: 630 },
  { name: "apple-touch-icon", width: 180, height: 180 },
];

const chrome = process.env.CHROME_PATH ? { executablePath: process.env.CHROME_PATH } : { channel: "chrome" };
// A page from a file cannot use another file as a mask without this flag.
const browser = await puppeteer.launch({ ...chrome, args: ["--allow-file-access-from-files"] });
try {
  for (const { name, width, height } of pictures) {
    const page = await browser.newPage();
    await page.setViewport({ width, height });
    await page.goto(new URL(`${name}.html`, import.meta.url).href, { waitUntil: "networkidle0" });
    await page.evaluate(() => document.fonts.ready);
    await page.screenshot({ path: fileURLToPath(new URL(`${name}.png`, import.meta.url)) });
  }
} finally {
  await browser.close();
}
