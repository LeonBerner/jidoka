/**
 * Balance: a pan balance on a plinth, both pans empty: live on the left,
 * staged on the right. The pointer's x tips the beam toward its side on a
 * spring, the further out the more, and the pans hang plumb from the beam's
 * ends. The pan on the pointer's side takes the bright edge. At rest the beam
 * sits a few degrees off level and the pivot is bright. The slider is how far
 * the beam can tip, in degrees.
 *
 * The beam runs along the screen's horizontal, (1, -1) on the ground, so its
 * tilt reads as a plain turn; everything is placed by `at(along, toward, z)`.
 */
const {
  Cam, circ, clamp, facing, fillet, fit, hull, open, poly, prism, proj, rad, ringAt, rings, run, seg,
  spring, stepS, disposer, mk, place, pointer, put, register, solid,
} = HL;

const H = Math.SQRT1_2;
const PL = 32, PD = 15, PH = 8;                      // plinth: half length, half depth, height
const CR = 4, Z0 = 96;                               // column radius; the pivot's height
const L = 64, BE = 2.2, BM = 3.8, BT = 3, HR = 6.5;  // beam: half length, half height at its ends and middle, thickness; hub radius
const HANG = 42, RP = 22, RF = 12, DP = 9, RB = 1.8;// pans: hanger drop, rim and foot radius, depth, rim width
const REST = 5, TMAX = 20, S = 1.65;                 // rest tilt and the slider's far end, in degrees; the scale

/** A world point from a distance along the beam's axis, a distance toward the viewer, and a height. */
const at = (a, b, z) => [(a + b) * H, (b - a) * H, z];
/** A ring turned so its u runs along the beam's axis and its v toward the viewer. */
const turn = (ring) => ring.map(({ u, v, nu, nv }) => ({ u: (u + v) * H, v: (v - u) * H, nu: (nu + nv) * H, nv: (nv - nu) * H }));
const moved = (ring, x, y) => ring.map((q) => ({ ...q, u: q.u + x, v: q.v + y }));
/** A point of the beam tipped th degrees (positive drops the right end): a along it, c up it, b toward the viewer. */
function beamAt(th, a, c, b) {
  const s = Math.sin(rad(th)), k = Math.cos(rad(th));
  return at(a * k + c * s, b, Z0 - a * s + c * k);
}
/** Where side s's pan hangs (-1 live, 1 staged): its centre along the axis, and its rim's height. */
const pan = (th, s) => ({ a: s * L * Math.cos(rad(th)), zt: Z0 - s * L * Math.sin(rad(th)) - HANG });

/** The most extreme poses, both ways at the slider's far end, so nothing leaves the frame. */
function extremes() {
  const pts = [at(0, 0, Z0 + HR)];
  for (const a of [-PL, PL]) for (const b of [-PD, PD]) pts.push(at(a, b, 0));
  for (const th of [-TMAX, TMAX]) for (const s of [-1, 1]) {
    const { a, zt } = pan(th, s);
    pts.push(beamAt(th, s * L, BE, 0), at(a - RP, 0, zt), at(a + RP, 0, zt), at(a, -RP, zt), at(a, RF, zt - DP));
  }
  return pts;
}

function mount({ stage, svg, read }, value) {
  const bag = disposer();
  let tmax = value, side = 0, drawn = NaN, over = null;
  const C = Cam(45, 0.5, S);
  fit(C, extremes(), 200, 166);
  const P = proj(C), front = facing(C), W = (p) => P(p[0], p[1], p[2]);

  // Back to front: the plinth, the column, the two pans, their hangers, then the beam and its hub.
  const g = mk("g", {}, svg);
  const [pr, pi] = rings(-PL, -PD, PL, PD, 8, 2);
  put(solid(g), prism(P, front, turn(pr), turn(pi), 0, PH));
  const [cr, ci] = rings(-CR, -CR, CR, CR, CR, 1.1);
  put(solid(g), prism(P, front, cr, ci, PH, Z0 - 6));

  const rim = circ(RP, 48), lip = circ(RP - RB, 48), foot = circ(RF, 32);
  const near = run(rim, front), seam = run(circ(RF - 1, 32), (q) => !front(q));
  const pans = [-1, 1].map((s) => {
    const grp = mk("g", {}, g);
    return {
      s, sil: mk("path", { class: "sil" }, grp), lip: mk("path", { class: "nf" }, grp),
      near: mk("path", { class: "nf lo" }, grp), seam: mk("path", { class: "nf lo" }, grp),
    };
  });
  const strings = mk("path", { class: "nf" }, g);
  const beam = fillet([[-L, -BE], [0, -BM], [L, -BE], [L, BE], [0, BM], [-L, BE]], [BE, 3, BE, BE, 3, BE]);
  const bBack = mk("path", { class: "lo" }, g), bFace = mk("path", { class: "sil" }, g);

  // The hub turns on its own centre, so it is drawn once: a disc with a second line for its thickness, and the pin.
  const disc = circ(HR, 28);
  mk("path", { d: poly(disc.map((q) => W(beamAt(0, q.u, q.v, BT / 2)))), class: "lo" }, g);
  const hub = mk("path", { d: poly(disc.map((q) => W(beamAt(0, q.u, q.v, BT / 2 + 1.6)))), class: "sil hi" }, g);
  const pin = mk("circle", { r: 1.4, class: "dot" }, g);
  place(pin, W(beamAt(0, 0, 0, BT / 2 + 1.6)));

  function draw(th) {
    bBack.setAttribute("d", poly(beam.map(([a, c]) => W(beamAt(th, a, c, -BT / 2)))));
    bFace.setAttribute("d", poly(beam.map(([a, c]) => W(beamAt(th, a, c, BT / 2)))));
    let d = "";
    for (const p of pans) {
      const { a, zt } = pan(th, p.s), [x, y] = at(a, 0, 0);
      p.sil.setAttribute("d", poly(hull(ringAt(P, moved(foot, x, y), zt - DP).concat(ringAt(P, moved(rim, x, y), zt)))));
      p.lip.setAttribute("d", poly(ringAt(P, moved(lip, x, y), zt)));
      p.near.setAttribute("d", open(ringAt(P, moved(near, x, y), zt)));
      p.seam.setAttribute("d", open(ringAt(P, moved(seam, x, y), zt - DP + 1.2)));
      const hook = W(beamAt(th, p.s * L, 0, 0));
      d += seg(hook, W(at(a - RP, 0, zt))) + seg(hook, W(at(a + RP, 0, zt)));
    }
    strings.setAttribute("d", d);
  }

  const tip = spring(REST);
  const B = register(stage, (dt) => {
    const moving = stepS(tip, dt);
    if (tip.x !== drawn) { drawn = tip.x; draw(drawn); }
    return moving;
  });
  bag.add(B.unregister);

  // The pivot never moves, so the side is read against its screen x: nothing that tips is ever under test.
  const px0 = P(0, 0, Z0)[0], reach = W(at(L, 0, Z0))[0] - px0, DEAD = HR * S;
  function aim() {
    const dx = over ? over[0] - px0 : 0, s = over && Math.abs(dx) > DEAD ? Math.sign(dx) : 0;
    tip.t = over ? clamp(dx / reach, -1, 1) * tmax : REST;
    if (s !== side) {
      side = s;
      for (const p of pans) { p.sil.classList.toggle("hi", p.s === s); p.lip.classList.toggle("hi", p.s === s); }
      hub.classList.toggle("hi", s === 0);
      pin.classList.toggle("m", s !== 0);
      read.textContent = s < 0 ? "live · 0" : s > 0 ? "staged · 0" : "rest";
    }
    B.wake();
  }

  draw(REST);
  read.textContent = "rest";
  bag.add(pointer(stage, { move: (p) => { over = p; aim(); }, leave: () => { over = null; aim(); } }));
  bag.add(() => svg.replaceChildren());

  return {
    set: (v) => { tmax = v; if (over) aim(); },
    destroy: bag.dispose,
  };
}

hairline({
  name: "balance",
  means: "A balance with two empty pans, live and staged: the beam tips toward the side the pointer is on, and that pan lights.",
  rules: [1, 3, 5, 8],
  range: [8, 14, 20],
  tour: [[95, 160], [305, 176], null],
  mount,
});
