// The round table of Inicio: who sits where, and the figures. The drawing is SVG built with DOM
// APIs; colors come from the provider (--fig, set through CSSOM, which the CSP allows).

export const MAX_SEATS = 6;

// seatPlan decides who gets a chair. items: [{sid, kind}] with kind need | busy | idle. Everyone
// sits while there is room; otherwise those who need you keep their own chair and the rest of
// their kind shares one ({kind, sids}).
export function seatPlan(items, max = MAX_SEATS) {
  const of = (k) => items.filter((x) => x.kind === k).map((x) => x.sid);
  const [need, busy, idle] = [of('need'), of('busy'), of('idle')];
  const seats = [];
  const seat = (kind, sids, room) => {
    const alone = sids.length <= room ? sids.length : room - 1;
    for (const sid of sids.slice(0, alone)) seats.push({ kind, sids: [sid] });
    if (sids.length > alone) seats.push({ kind, sids: sids.slice(alone) });
  };
  const later = (...lists) => lists.filter((l) => l.length).length;
  seat('need', need, max - later(busy, idle));
  seat('busy', busy, max - seats.length - later(idle));
  seat('idle', idle, max - seats.length);
  return seats;
}

// seatAngles spreads n chairs around the table, in degrees clockwise from the right, starting at
// the top left. With one chair it is the top one.
export function seatAngles(n) {
  if (n === 1) return [-90];
  const step = 360 / n;
  return Array.from({ length: n }, (_, i) => -90 - (n === 2 ? 45 : step / 2) + i * (n === 2 ? 90 : step));
}

// labelAbove: under the seats at the upper sides, the label would cover the text in the middle of
// the table, so it goes over the head. The seats nearer the top have room under them.
export function labelAbove(deg) {
  const y = Math.sin(deg * Math.PI / 180);
  return y < -.3 && y > -.75;
}

const NS = 'http://www.w3.org/2000/svg';
function svg(tag, attrs, ...kids) {
  const e = document.createElementNS(NS, tag);
  for (const [k, v] of Object.entries(attrs)) e.setAttribute(k, v);
  e.append(...kids);
  return e;
}
const clay = (...kids) => svg('g', { filter: 'url(#clay)' }, ...kids);
const limb = (d, width) => svg('path', { class: 'fig-limb', d, 'stroke-width': width });

function face(mood) {
  const g = svg('g', { class: 'fig-face' });
  for (const x of [-8, 8]) {
    g.append(mood === 'idle'
      ? svg('path', { class: 'fig-line', d: `M${x - 3} -2 q3 3.4 6 0`, 'stroke-width': 2.6 })
      : svg('ellipse', { class: 'fig-eye', cx: x, cy: -2, rx: 2.7, ry: 3.5 }));
  }
  g.append(svg('path', { class: 'fig-line', d: mood === 'stuck' ? 'M-5 9 q5 -5 10 0' : 'M-6 5 q6 6 12 0', 'stroke-width': 2.4 }));
  return g;
}

// figure draws someone sitting at the table, seen from above. deg is the seat's angle: the body
// turns to the table and the face stays upright. mood: hand (needs you), stuck (needs you because
// something fails), busy (with a laptop) or idle (resting).
export function figure(color, deg, mood) {
  const rad = deg * Math.PI / 180;
  const [x, y] = [-Math.cos(rad) * 5, -Math.sin(rad) * 5];
  const turned = (...kids) => clay(svg('g', { transform: `rotate(${deg + 90})` }, ...kids));
  const raised = mood === 'hand' || mood === 'stuck';
  const s = svg('svg', { class: 'fig', viewBox: '-75 -75 150 150', 'aria-hidden': 'true', focusable: 'false' });
  s.style.setProperty('--fig', color);
  s.append(turned(limb('M-34 -2 Q0 -46 34 -2', 17)));
  const body = turned(svg('ellipse', { class: 'fig-fill', cx: 0, cy: -1, rx: 32, ry: 23 }), limb('M-27 4 Q-38 24 -17 38', 14));
  if (!raised) body.firstChild.append(limb('M27 4 Q38 24 17 38', 14));
  s.append(body);
  if (mood === 'busy') {
    s.append(turned(svg('rect', { class: 'fig-laptop', x: -19, y: 36, width: 38, height: 24, rx: 4 }),
      svg('rect', { class: 'fig-screen', x: -15, y: 52, width: 30, height: 4.5, rx: 2 })));
  }
  if (raised) {
    const arm = clay(limb('M17 -6 Q40 -14 37 -44', 14), svg('circle', { class: 'fig-fill', cx: 37, cy: -48, r: 11.5 }),
      limb('M30 -54 L27 -61 M37 -57 L37 -65 M44 -54 L47 -60', 6.5));
    arm.classList.add('fig-arm');
    s.append(arm);
  }
  s.append(clay(svg('circle', { class: 'fig-fill', cx: x, cy: y, r: 25 })));
  const f = face(mood);
  f.setAttribute('transform', `translate(${x * 2.1} ${y * 1.9 + 1})`);
  s.append(f);
  return s;
}

// head is the small portrait used in lists.
export function head(color, mood) {
  const s = svg('svg', { class: 'fig head' + (mood === 'hand' || mood === 'stuck' ? ' up' : ''), viewBox: '-32 -32 64 64', 'aria-hidden': 'true', focusable: 'false' });
  s.style.setProperty('--fig', color);
  s.append(clay(svg('circle', { class: 'fig-fill', cx: 0, cy: 0, r: 26 })), face(mood));
  return s;
}
