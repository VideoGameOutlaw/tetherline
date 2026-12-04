import { test, expect } from '@playwright/test';

const frameOf = async (page, name) => Number(await page.getByRole('article', { name, exact: true }).locator('.frame').textContent());

async function ready(page) {
  await page.goto('/');
  await expect(page.getByRole('status', { name: 'Simulation status' })).toContainText('virtual time');
}

test('two peers and a spectator run the match', async ({ page }) => {
  await ready(page);
  await expect(page.getByRole('img', { name: 'Peer 1 view of the arena' })).toBeVisible();
  await expect(page.getByRole('img', { name: 'Peer 2 view of the arena' })).toBeVisible();
  await expect(page.getByRole('img', { name: 'Spectator view of the arena' })).toBeVisible();
  await expect.poll(() => frameOf(page, 'Peer 1')).toBeGreaterThan(60);
  // At 100 ms round trip the bots mispredict and roll back.
  await expect.poll(async () => Number(await page.locator('.rollbacks').first().textContent())).toBeGreaterThan(0);
});

test('delay-based mode never rolls back', async ({ page }) => {
  await ready(page);
  await page.getByRole('radio', { name: 'Delay-based' }).check();
  await expect.poll(() => frameOf(page, 'Peer 1')).toBeGreaterThan(90);
  await expect(page.locator('.rollbacks').first()).toHaveText('0');
});

test('four players', async ({ page }) => {
  await ready(page);
  await page.getByRole('radio', { name: 'Four' }).check();
  await expect(page.getByRole('img', { name: 'Peer 4 view of the arena' })).toBeVisible();
  await expect.poll(() => frameOf(page, 'Peer 4')).toBeGreaterThan(30);
});

test('sliders change the network', async ({ page }) => {
  await ready(page);
  const rtt = page.getByRole('slider', { name: 'Round-trip time' });
  await rtt.fill('0');
  await expect(page.locator('#rtt-out')).toHaveText('0 ms');
  await page.getByRole('slider', { name: 'Jitter' }).fill('0');
  await page.getByRole('slider', { name: 'Packet loss' }).fill('0');
  await page.getByRole('button', { name: 'Restart match' }).click();
  await expect.poll(() => frameOf(page, 'Peer 1')).toBeGreaterThan(120);
  // With a perfect network nothing is mispredicted.
  await expect(page.locator('.rollbacks').first()).toHaveText('0');
});

test('an injected desync is reported at its frame', async ({ page }) => {
  await ready(page);
  await expect.poll(() => frameOf(page, 'Peer 1')).toBeGreaterThan(30);
  await page.getByRole('button', { name: 'Inject desync' }).click();
  const msg = await page.getByRole('status', { name: 'Simulation status' }).textContent();
  const f = Number(msg.match(/frame (\d+)/)[1]);
  const peer1 = page.getByRole('article', { name: 'Peer 1', exact: true });
  await expect(peer1.locator('.desync')).toContainText(`state at frame ${f + 1}`);
});

test('keyboard moves player 1', async ({ page }) => {
  await ready(page);
  await page.getByRole('checkbox', { name: 'Bot plays player 1' }).uncheck();
  await page.locator('h1').click();
  await page.keyboard.down('ArrowRight');
  await page.waitForTimeout(800);
  await page.keyboard.up('ArrowRight');
  await expect.poll(() => page.evaluate(() => JSON.parse(tetherline.snapshot()).peers[0].players[0][0] / 16)).toBeGreaterThan(100);
});

for (const width of [375, 1024]) {
  test(`fits ${width}px with fallback fonts`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    await page.addInitScript(() => {
      const s = document.createElement('style');
      s.textContent = ':root { --serif: Verdana, sans-serif !important; --sans: Verdana, sans-serif !important; }';
      document.addEventListener('DOMContentLoaded', () => document.head.appendChild(s));
    });
    await ready(page);
    await expect.poll(() => frameOf(page, 'Peer 1')).toBeGreaterThan(30);
    const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
    expect(overflow).toBe(0);
    for (const name of ['Round-trip time', 'Jitter', 'Packet loss', 'Input delay']) {
      const box = await page.getByRole('slider', { name }).boundingBox();
      const parent = await page.getByRole('slider', { name }).locator('..').boundingBox();
      expect(box.x).toBeGreaterThanOrEqual(parent.x - 0.5);
      expect(box.x + box.width).toBeLessThanOrEqual(parent.x + parent.width + 0.5);
    }
    // Every canvas has drawn something other than blank.
    const blank = await page.evaluate(() => [...document.querySelectorAll('canvas.arena, #tether')].filter(c => {
      const d = c.getContext('2d').getImageData(0, 0, c.width, c.height).data;
      for (let i = 0; i < d.length; i += 4) if (d[i + 3] && (d[i] < 200 || d[i + 1] < 200)) return false;
      return true;
    }).length);
    expect(blank).toBe(0);
    await page.screenshot({ path: `test-results/page-${width}.png`, fullPage: true });
  });
}

test('keyboard play keeps Space for the game and controls usable', async ({ page }) => {
  const errors = [];
  page.on('pageerror', e => errors.push(String(e)));
  page.on('console', m => { if (m.type() === 'error') errors.push(m.text()); });
  await ready(page);
  const bot = page.getByRole('checkbox', { name: 'Bot plays player 1' });
  await bot.click();
  await expect(bot).not.toBeChecked();
  // The click leaves focus on the game, so Space fires instead of ticking the box again.
  await expect(page.getByRole('img', { name: 'Peer 1 view of the arena' })).toBeFocused();
  await page.keyboard.down('Space');
  await page.waitForTimeout(300);
  await page.keyboard.up('Space');
  await expect(bot).not.toBeChecked();
  await expect.poll(() => page.evaluate(() => (JSON.parse(tetherline.snapshot()).peers[0].shots || []).filter(s => s[2] === 0).length)).toBeGreaterThan(0);
  // A focused button still answers Space, and a focused radio button the arrows.
  const restart = page.getByRole('button', { name: 'Restart match' });
  await restart.focus();
  await expect.poll(() => frameOf(page, 'Peer 1')).toBeGreaterThan(60);
  await page.keyboard.press('Space');
  await expect.poll(() => frameOf(page, 'Peer 1')).toBeLessThan(60);
  await page.getByRole('radio', { name: 'Two' }).focus();
  await page.keyboard.press('ArrowRight');
  await expect(page.getByRole('radio', { name: 'Four' })).toBeChecked();
  await bot.focus();
  await page.keyboard.press('Space');
  await expect(bot).toBeChecked();
  expect(errors).toEqual([]);
});

test('controls used before the module loads cause no errors', async ({ page }) => {
  const errors = [];
  page.on('pageerror', e => errors.push(String(e)));
  page.on('console', m => { if (m.type() === 'error') errors.push(m.text()); });
  let release;
  const held = new Promise(r => { release = r; });
  await page.route('**/tetherline.wasm', async route => { await held; await route.continue(); });
  await page.goto('/');
  await page.getByRole('slider', { name: 'Round-trip time' }).fill('200');
  await page.getByRole('button', { name: 'Restart match' }).click();
  await page.getByRole('button', { name: 'Inject desync' }).click();
  await page.getByRole('checkbox', { name: 'Bot plays player 1' }).uncheck();
  await page.keyboard.press('KeyD');
  release();
  await expect(page.getByRole('status', { name: 'Simulation status' })).toContainText('virtual time');
  await expect.poll(() => frameOf(page, 'Peer 1')).toBeGreaterThan(30);
  expect(errors).toEqual([]);
});
