/**
 * Andon: a signal tower on a thin post, three lamps stacked under a domed cap,
 * each bulb a dim dot, and a pull cord hanging under them with its toggle
 * bright. The pointer picks a lamp by height: it takes the bright edge and
 * lifts, and the lamps above it follow, staggered outwards on the 700ms lift
 * curve. The cord sways toward the pointer on a spring. The slider is the lift.
 *
 * The hit test reads bands of screen height round the middle of each lamp's
 * rest front face, which never move, so a lamp lifting out from under the
 * pointer cannot flip the choice.
 */
const {
  Cam, clamp, facing, fit, hull, open, poly, prism, proj, rad, ringAt, rrect, run,
  spring, stepS, tset, tval, tdone, tween, disposer, mk, place, pointer, put, register, solid,
} = HL;

/** A round footprint of radius r about (x, y), inset by b: rrect with enough steps to stay round when large. */
const disc = (r, b = 0, x = 0, y = 0, n = 12) => rrect(x - r + b, y - r + b, x + r - b, y + r - b, r - b, n);

const PLATE = 11, PH = 4, POST = 2.2, BODY = 11, ZB = 46, BH = 7;
const R = 12, H = 17, SEAM = 2.5, Z0 = ZB + BH + SEAM, CAP = 8;
const GMAX = 7, ABOVE = 0.5, STEP = 45;
const NAMES = ["running", "attention", "stopped"]; // bottom to top
const PIV = [10 * Math.SQRT1_2, -10 * Math.SQRT1_2, ZB], CORD = 24, TOG = 2.6, TH = 6, SWAY = [-4, 16], GAIN = 0.5;
const U = [Math.SQRT1_2, -Math.SQRT1_2]; // the ground direction that runs to the right on screen
const ZTOP = Z0 + 3 * (H + SEAM) + CAP; // the cap's top at rest

/** The four ground points of a round of radius r that reach the screen's left, right, back and front. */
const ext = (r, z) => { const c = r * Math.SQRT1_2; return [[c, -c, z], [-c, c, z], [-c, -c, z], [c, c, z]]; };

function mount({ stage, svg, read }, value) {
  const bag = disposer();
  let lift = value, act = -1;

  // Fitted to the tallest pose: the bottom lamp chosen at the slider's far end.
  const C = Cam(45, 0.5, 2.2);
  fit(C, [[-PLATE, -PLATE, 0], [PLATE, PLATE, 0], [PLATE, -PLATE, 0], [-PLATE, PLATE, 0],
    ...ext(R, Z0), ...ext(R * 0.55, ZTOP + GMAX * (1 + ABOVE))], 200, 166);
  const P = proj(C), front = facing(C);

  const g = mk("g", {}, svg);
  const [pr, pi] = [rrect(-PLATE, -PLATE, PLATE, PLATE, 4.5, 6), rrect(-PLATE + 1.5, -PLATE + 1.5, PLATE - 1.5, PLATE - 1.5, 3, 6)];
  put(solid(g), prism(P, front, pr, pi, 0, PH));
  put(solid(g), prism(P, front, disc(POST, 0, 0, 0, 6), disc(POST, 0.6, 0, 0, 6), PH, ZB));

  // The cord and its toggle hang from under the body, so the body is painted after them.
  const cord = mk("path", { class: "nf" }, g), tog = solid(g);
  tog.sil.classList.add("hi");
  put(solid(g), prism(P, front, disc(BODY), disc(BODY, 1.2), ZB, ZB + BH));

  // Three lamps and the cap, bottom to top: each has its rest foot and one tween for its lift.
  const lampRing = disc(R), lampIn = disc(R, 1.3);
  const capFoot = disc(R), capMid = disc(R * 0.86), capTop = disc(R * 0.55), capIn = disc(R * 0.55, 1.2);
  const capPaths = (z) => ({
    sil: poly(hull([...ringAt(P, capFoot, z), ...ringAt(P, capMid, z + CAP * 0.5), ...ringAt(P, capTop, z + CAP)])),
    crease: open(ringAt(P, run(capIn, front), z + CAP)),
  });
  const units = [0, 1, 2, 3].map((i) => {
    const el = solid(g);
    return {
      z0: Z0 + i * (H + SEAM),
      paths: i < 3 ? (z) => prism(P, front, lampRing, lampIn, z, z + H) : capPaths,
      // a lamp's bulb, on the middle of its face, and dark: nothing waits on it
      bulb: i < 3 ? mk("circle", { r: 2, class: "dot off" }, el.g) : null,
      tw: tween(0), el, drawn: NaN,
    };
  });

  const sway = spring(0, { eps: 0.05 });
  let swayDrawn = NaN;
  function drawCord(th) {
    if (th === swayDrawn) return;
    swayDrawn = th;
    const s = Math.sin(rad(th)) * CORD, x = PIV[0] + s * U[0], y = PIV[1] + s * U[1], z = PIV[2] - Math.cos(rad(th)) * CORD;
    cord.setAttribute("d", open([P(...PIV), P(x, y, z)]));
    put(tog, prism(P, front, disc(TOG, 0, x, y, 6), disc(TOG, 0.7, x, y, 6), z - TH, z));
  }

  const B = register(stage, (dt, now) => {
    let moving = stepS(sway, dt);
    drawCord(sway.x);
    // A unit never sinks below the one under it, so the stack stays a stack while the stagger runs.
    let below = 0;
    for (const u of units) {
      const off = Math.max(tval(u.tw, now), below);
      below = off;
      if (!tdone(u.tw, now)) moving = true;
      if (off === u.drawn) continue;
      u.drawn = off;
      put(u.el, u.paths(u.z0 + off));
      if (u.bulb) place(u.bulb, P(R * Math.SQRT1_2, R * Math.SQRT1_2, u.z0 + off + H / 2));
    }
    return moving;
  });
  bag.add(B.unregister);

  // Hit bands: screen heights round the middle of each lamp's REST front face, under the pointer's x.
  // They never move, and nothing draws them.
  const ax = P(0, 0, 0)[0], sx = P(U[0], U[1], 0)[0] - ax, half = ((H + SEAM) / 2) * (P(0, 0, 0)[1] - P(0, 0, 1)[1]);
  const mids = units.slice(0, 3).map((u) => u.z0 + H / 2);
  const faceY = (z, x) => {
    const w = clamp((x - ax) / sx, -R, R), d = Math.sqrt(R * R - w * w) * Math.SQRT1_2;
    return P(w * U[0] + d, w * U[1] + d, z)[1];
  };
  function hit([x, y]) {
    if (Math.abs(x - ax) > R * sx + 12) return -1;
    const cy = mids.map((z) => faceY(z, x));
    if (y < cy[2] - half * 3.5 || y > cy[0] + half * 1.2) return -1;
    let best = 0;
    cy.forEach((c, i) => { if (Math.abs(y - c) < Math.abs(y - cy[best])) best = i; });
    return best;
  }

  /** Lifts lamp a, and the lamps above it a little more (-1 sets them all down), staggered outwards from a, or from the one let go. */
  function apply(a) {
    const now = performance.now(), from = a >= 0 ? a : act;
    act = a;
    units.forEach((u, i) => {
      const off = a < 0 || i < a ? 0 : i === a ? lift : lift * (1 + ABOVE);
      tset(u.tw, off, now, Math.abs(i - from) * STEP);
      u.el.sil.classList.toggle("hi", i === a);
    });
    tog.sil.classList.toggle("hi", a < 0);
    read.textContent = a < 0 ? "rest" : `${NAMES[a]} · 0`;
    B.wake();
  }

  const pivX = P(...PIV)[0];
  bag.add(pointer(stage, {
    move: (p) => {
      sway.t = clamp((p[0] - pivX) * GAIN, SWAY[0], SWAY[1]);
      const a = hit(p);
      if (a !== act) apply(a); else B.wake();
    },
    leave: () => { sway.t = 0; if (act !== -1) apply(-1); else B.wake(); },
  }));
  bag.add(() => svg.replaceChildren());

  return {
    set: (v) => { lift = v; if (act >= 0) apply(act); },
    destroy: bag.dispose,
  };
}

hairline({
  name: "andon",
  means: "A signal tower with every lamp dark: the lamp under the pointer lifts and counts what waits on it, nothing.",
  rules: [1, 2, 4, 5],
  range: [3, 5, 7],
  tour: [[188, 104], [232, 140], [198, 178], null],
  mount,
});
