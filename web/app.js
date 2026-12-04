'use strict';
// Draws what the WebAssembly module simulates. All game logic, every peer
// and the network live in Go; this file only reads controls and paints.

const COLORS = ['#c8432b', '#d9a032', '#2f6f73', '#6b4c8a'];
const INK = '#1d2a3a', RULE = '#d9cfbd', PAPER = '#f6f1e7';
const $ = (s, el = document) => el.querySelector(s);
const ui = {
  rtt: $('#rtt'), jitter: $('#jitter'), loss: $('#loss'), delay: $('#delay'),
  autopilot: $('#autopilot'), peers: $('#peers'), net: $('#net'), tether: $('#tether'),
};
let cards = [];
let keys = 0;
let last = 0;

function mode() { return document.querySelector('input[name=mode]:checked').value; }
function players() { return Number(document.querySelector('input[name=players]:checked').value); }

function label() {
  $('#rtt-out').textContent = ui.rtt.value + ' ms';
  $('#jitter-out').textContent = ui.jitter.value + ' ms';
  $('#loss-out').textContent = ui.loss.value + ' %';
  $('#delay-out').textContent = ui.delay.value + (ui.delay.value === '1' ? ' frame' : ' frames');
}

// The controls are on screen before the WebAssembly module has loaded;
// until then they only update their labels.
const live = () => typeof window.tetherline === 'object';

function restart() {
  label();
  if (!live()) return;
  const err = tetherline.start(players(), mode(), Number(ui.delay.value), Number(ui.rtt.value), Number(ui.jitter.value), Number(ui.loss.value));
  if (err) { ui.net.textContent = err; return; }
  tetherline.setKeys(ui.autopilot.checked ? -1 : keys);
  buildCards(players());
}

function buildCards(n) {
  ui.peers.textContent = '';
  cards = [];
  const tpl = $('#peer-tpl');
  for (let i = 0; i <= n; i++) {
    const el = tpl.content.firstElementChild.cloneNode(true);
    const spectator = i === n;
    const name = spectator ? 'Spectator' : 'Peer ' + (i + 1);
    $('h3', el).textContent = name;
    el.setAttribute('aria-label', name);
    $('.badge', el).textContent = spectator ? 'watches peer 1' : (i === 0 ? 'player 1' : 'player ' + (i + 1));
    $('.arena', el).setAttribute('aria-label', (spectator ? 'Spectator' : 'Peer ' + (i + 1)) + ' view of the arena');
    if (i === 0) $('.arena', el).tabIndex = 0; // the keyboard plays here when the bot is off
    $('.depth', el).setAttribute('aria-label', 'Rollback depth per tick');
    $('.timeline', el).setAttribute('aria-label', 'Predicted and confirmed inputs');
    ui.peers.appendChild(el);
    cards.push(el);
  }
}

function kite(ctx, x, y, face, color, r, ghost) {
  const a = -face * Math.PI / 4;
  const c = Math.cos(a), s = Math.sin(a);
  const pt = (f, side) => [x + c * f - s * side, y + s * f + c * side];
  const pts = [pt(r * 1.5, 0), pt(-r * 0.1, r * 0.95), pt(-r * 1.2, 0), pt(-r * 0.1, -r * 0.95)];
  ctx.beginPath();
  ctx.moveTo(...pts[0]);
  for (const p of pts.slice(1)) ctx.lineTo(...p);
  ctx.closePath();
  ctx.globalAlpha = ghost ? 0.25 : 1;
  ctx.fillStyle = color;
  ctx.fill();
  ctx.strokeStyle = INK;
  ctx.lineWidth = 1.4;
  ctx.stroke();
  ctx.beginPath();
  ctx.moveTo(...pts[0]);
  ctx.lineTo(...pts[2]);
  ctx.moveTo(...pts[1]);
  ctx.lineTo(...pts[3]);
  ctx.lineWidth = 0.8;
  ctx.stroke();
  const [tx, ty] = pts[2];
  ctx.beginPath();
  ctx.moveTo(tx, ty);
  for (let k = 1; k <= 3; k++) {
    const [bx, by] = pt(-r * (1.2 + k * 0.7), (k % 2 ? 1 : -1) * r * 0.35);
    ctx.lineTo(bx, by);
  }
  ctx.lineWidth = 1;
  ctx.stroke();
  ctx.globalAlpha = 1;
}

function drawArena(cv, p) {
  const ctx = cv.getContext('2d');
  const k = cv.width / 480;
  ctx.fillStyle = PAPER;
  ctx.fillRect(0, 0, cv.width, cv.height);
  ctx.strokeStyle = '#ebe2d0';
  ctx.lineWidth = 1;
  for (let x = 0; x <= 480; x += 30) { ctx.beginPath(); ctx.moveTo(x * k, 0); ctx.lineTo(x * k, cv.height); ctx.stroke(); }
  for (let y = 0; y <= 270; y += 30) { ctx.beginPath(); ctx.moveTo(0, y * k); ctx.lineTo(cv.width, y * k); ctx.stroke(); }
  for (const s of p.shots || []) {
    ctx.beginPath();
    ctx.arc(s[0] / 16 * k, s[1] / 16 * k, 3 * k, 0, 2 * Math.PI);
    ctx.fillStyle = COLORS[s[2]];
    ctx.fill();
  }
  (p.players || []).forEach((pl, i) => {
    const [x, y, face, hp, alive, stun, score] = pl;
    const px = x / 16 * k, py = y / 16 * k;
    kite(ctx, px, py, face, COLORS[i], 10 * k, !alive);
    if (alive) {
      ctx.fillStyle = RULE;
      ctx.fillRect(px - 12 * k, py - 20 * k, 24 * k, 3 * k);
      ctx.fillStyle = COLORS[i];
      ctx.fillRect(px - 12 * k, py - 20 * k, 24 * k * hp / 100, 3 * k);
      if (stun > 0) {
        ctx.beginPath();
        ctx.setLineDash([3, 3]);
        ctx.arc(px, py, 15 * k, 0, 2 * Math.PI);
        ctx.strokeStyle = INK;
        ctx.stroke();
        ctx.setLineDash([]);
      }
    }
    ctx.fillStyle = INK;
    ctx.font = '15px Georgia, serif';
    ctx.fillText('P' + (i + 1) + ': ' + score, 8 + i * 70, 20);
  });
}

// fit sizes a canvas's backing store to its displayed size, so text and
// lines stay crisp at every width; it returns the scale to CSS pixels.
function fit(cv) {
  const dpr = window.devicePixelRatio || 1;
  const w = Math.round(cv.clientWidth * dpr), h = Math.round(cv.clientHeight * dpr);
  if (w > 0 && h > 0 && (cv.width !== w || cv.height !== h)) { cv.width = w; cv.height = h; }
  const ctx = cv.getContext('2d');
  ctx.setTransform(1, 0, 0, 1, 0, 0);
  return dpr;
}

function drawDepth(cv, depth) {
  fit(cv);
  const ctx = cv.getContext('2d');
  ctx.clearRect(0, 0, cv.width, cv.height);
  const w = cv.width / 120, h = cv.height - 12;
  ctx.strokeStyle = RULE;
  ctx.beginPath(); ctx.moveTo(0, cv.height - 0.5); ctx.lineTo(cv.width, cv.height - 0.5); ctx.stroke();
  ctx.fillStyle = COLORS[0];
  const start = 120 - depth.length;
  depth.forEach((d, i) => {
    if (d > 0) {
      const bh = Math.min(d, 8) / 8 * h;
      ctx.fillRect((start + i) * w, cv.height - bh, Math.max(1, w - 1), bh);
    }
  });
  ctx.fillStyle = '#5a6472';
  ctx.font = Math.round(11 * (window.devicePixelRatio || 1)) + 'px Georgia, serif';
  const max = depth.reduce((a, b) => Math.max(a, b), 0);
  ctx.fillText('rollback depth, last 2 s (max ' + max + ')', 2, 11 * (window.devicePixelRatio || 1));
}

function drawTimeline(cv, tl) {
  fit(cv);
  const ctx = cv.getContext('2d');
  ctx.clearRect(0, 0, cv.width, cv.height);
  const n = tl.length || 1, w = cv.width / n;
  for (let i = 0; i < tl.length; i++) {
    const x = i * w + 1, y = 3, cw = w - 2, ch = cv.height - 6;
    const c = tl[i];
    if (c === ' ') continue;
    ctx.lineWidth = 1.5;
    if (c === 'c') { ctx.fillStyle = INK; ctx.fillRect(x, y, cw, ch); }
    else if (c === 'x') { ctx.fillStyle = COLORS[0]; ctx.fillRect(x, y, cw, ch); }
    else if (c === 'p') { ctx.strokeStyle = INK; ctx.strokeRect(x + 0.75, y + 0.75, cw - 1.5, ch - 1.5); }
    else { ctx.strokeStyle = RULE; ctx.strokeRect(x + 0.75, y + 0.75, cw - 1.5, ch - 1.5); }
  }
}

function nodeX(id, n, width) {
  const slot = id >= 4 ? n : id;
  return 44 + slot * (width - 88) / n;
}

function drawTether(v) {
  const cv = ui.tether;
  const dpr = fit(cv);
  const ctx = cv.getContext('2d');
  ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
  const n = v.peers.length - 1;
  const W = cv.width / dpr, mid = 60;
  ctx.clearRect(0, 0, W, cv.height / dpr);
  const sag = 8 + Math.min(Number(ui.rtt.value), 300) / 300 * 46;
  const arc = (a, b, t, up) => {
    const xa = nodeX(a, n, W), xb = nodeX(b, n, W);
    const cx = (xa + xb) / 2, cy = mid + (up ? -sag : sag) * Math.min(1, Math.abs(xb - xa) / (W / 2));
    const x = (1 - t) * (1 - t) * xa + 2 * (1 - t) * t * cx + t * t * xb;
    const y = (1 - t) * (1 - t) * mid + 2 * (1 - t) * t * cy + t * t * mid;
    return [x, y, xa, xb, cx, cy];
  };
  const pairs = [];
  for (let i = 0; i < n; i++) for (let j = i + 1; j < n; j++) pairs.push([i, j]);
  pairs.push([0, 4]);
  ctx.lineWidth = 1;
  for (const [a, b] of pairs) {
    for (const up of [true, false]) {
      const [, , xa, xb, cx, cy] = arc(a, b, 0, up);
      ctx.strokeStyle = RULE;
      ctx.beginPath(); ctx.moveTo(xa, mid); ctx.quadraticCurveTo(cx, cy, xb, mid); ctx.stroke();
    }
  }
  for (const p of v.packets || []) {
    const up = p.from < p.to;
    const a = Math.min(p.from, p.to), b = Math.max(p.from, p.to);
    const t = up ? p.t : 1 - p.t;
    const [x, y] = arc(a, b, Math.max(0, Math.min(1, t)), up);
    ctx.beginPath();
    ctx.arc(x, y, 3, 0, 2 * Math.PI);
    ctx.fillStyle = p.from >= 4 ? INK : COLORS[p.from];
    ctx.fill();
  }
  ctx.font = '14px Georgia, serif';
  ctx.textAlign = 'center';
  v.peers.forEach(pv => {
    const x = nodeX(pv.id, n, W);
    ctx.beginPath();
    ctx.arc(x, mid, 9, 0, 2 * Math.PI);
    ctx.fillStyle = pv.spectator ? PAPER : COLORS[pv.id];
    ctx.fill();
    ctx.strokeStyle = INK;
    ctx.stroke();
    ctx.fillStyle = INK;
    ctx.fillText(pv.spectator ? 'spectator' : 'peer ' + (pv.id + 1), x, mid + 32);
  });
  ctx.textAlign = 'start';
}

function render(v) {
  if (!v.peers) return;
  drawTether(v);
  const p0 = v.peers[0];
  ui.net.textContent = `virtual time ${(v.now / 1000).toFixed(1)} s · measured RTT ${p0.rtt.toFixed(0)} ms · ${(v.packets || []).length} packets in flight · ${v.sent} sent, ${v.lost} lost`;
  v.peers.forEach((pv, i) => {
    const el = cards[i];
    if (!el) return;
    drawArena($('.arena', el), pv);
    $('.frame', el).textContent = pv.frame;
    $('.confirmed', el).textContent = pv.confirmed;
    $('.rollbacks', el).textContent = pv.rollbacks;
    $('.resim', el).textContent = pv.frames ? Math.round(100 * pv.resim / pv.frames) + ' %' : '0 %';
    $('.stalls', el).textContent = pv.stalls + pv.skips;
    drawDepth($('.depth', el), pv.depth || []);
    drawTimeline($('.timeline', el), pv.timeline || '');
    const d = $('.desync', el);
    d.hidden = !pv.desync;
    d.textContent = pv.desync ? 'Desync found. ' + pv.desync : '';
  });
}

function frame(t) {
  const dt = last ? Math.min(t - last, 100) : 16.7;
  last = t;
  tetherline.advance(dt);
  render(JSON.parse(tetherline.snapshot()));
  requestAnimationFrame(frame);
}

const KEYMAP = {
  ArrowUp: 1, KeyW: 1, ArrowDown: 2, KeyS: 2, ArrowLeft: 4, KeyA: 4, ArrowRight: 8, KeyD: 8,
  Space: 16, KeyJ: 16, ShiftLeft: 32, ShiftRight: 32, KeyK: 32,
};
// ownsKey reports whether the focused control uses the key itself: sliders
// and radio buttons take the arrows, buttons and check boxes take Space.
function ownsKey(el, code) {
  if (el instanceof HTMLInputElement && el.type === 'range') return true;
  const arrow = code.startsWith('Arrow');
  if (el instanceof HTMLInputElement && el.type === 'radio') return arrow || code === 'Space';
  if (el instanceof HTMLButtonElement || (el instanceof HTMLInputElement && el.type === 'checkbox')) return code === 'Space';
  return false;
}
function onKey(e, down) {
  const bit = KEYMAP[e.code];
  if (!bit || ui.autopilot.checked || !live()) return;
  const owned = ownsKey(e.target, e.code);
  if (down && owned) return;
  if (!owned) e.preventDefault();
  keys = down ? keys | bit : keys & ~bit;
  tetherline.setKeys(keys);
}
addEventListener('keydown', e => onKey(e, true));
addEventListener('keyup', e => onKey(e, false));
addEventListener('blur', () => { keys = 0; if (live()) tetherline.setKeys(ui.autopilot.checked ? -1 : 0); });

for (const el of [ui.rtt, ui.jitter, ui.loss]) {
  el.addEventListener('input', () => { label(); if (live()) tetherline.setNet(Number(ui.rtt.value), Number(ui.jitter.value), Number(ui.loss.value)); });
}
ui.delay.addEventListener('change', restart);
ui.delay.addEventListener('input', label);
document.querySelectorAll('input[name=mode], input[name=players]').forEach(el => el.addEventListener('change', restart));
$('#restart').addEventListener('click', restart);
$('#inject').addEventListener('click', () => {
  if (!live()) return;
  const f = tetherline.inject();
  ui.net.textContent = 'Peer 2 will diverge in frame ' + f + '.';
});
ui.autopilot.addEventListener('change', () => {
  keys = 0;
  if (!live()) return;
  tetherline.setKeys(ui.autopilot.checked ? -1 : 0);
  // Hand the keyboard to the game: Space would otherwise tick the box again.
  if (!ui.autopilot.checked && cards[0]) $('.arena', cards[0]).focus();
});

addEventListener('tetherline-ready', () => { restart(); requestAnimationFrame(frame); });
const go = new Go();
WebAssembly.instantiateStreaming(fetch('tetherline.wasm'), go.importObject)
  .then(r => go.run(r.instance))
  .catch(err => { ui.net.textContent = 'Could not start the simulation: ' + err; });
