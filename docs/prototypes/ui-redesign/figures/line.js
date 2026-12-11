/**
 * Line: a bare conveyor on the diagonal. Slats ride a belt between two side
 * frames on legs, over a roller at each end and under one gate, and nothing
 * rides on them. The belt never stops. Hovering it slows the belt so a slot
 * can be read: the slat under the pointer takes the bright edge from the gate,
 * and the read-out names it and what it holds, which is nothing. The slider is
 * the belt's rate, in world units a second.
 *
 * The pattern: dilate time. A spring on the rate, a phase the tick integrates,
 * and a hit test on the belt's own plane, which never moves.
 */
const {
  Cam, circ, facing, fillet, fit, hull, poly, prism, proj, rings, rrect, unproj, spring, stepS,
  reducedMotion, disposer, mk, pointer, put, register, solid,
} = HL;

// The belt: L between the axles, 2·W2 wide, its top at H. Slats every SP, SL long, NL round the loop.
const L = 144, W2 = 20, H = 52, TH = 2.5, SP = 16, SL = 12, NL = 20, LOOP = NL * SP, SLOW = 0.18;
// The side frames stand at ±Y, PT thick, rising LIP over the belt; their ends round the rollers.
const Y = 22, PT = 3, LIP = 4, R = 9, ZC = H - TH - R, RP = R + TH + LIP, ZB = ZC - RP;
// The gate stands on both frames at XG; its posts run from GI to GO, its opening up to ZI, its top at ZO.
const XG = L * 0.36, GT = 4, GO = Y + PT / 2 + 3, GI = GO - 6, ZG = H + LIP, ZI = ZG + 26, ZO = ZG + 33;
const LEGS = [L * 0.16, L * 0.84];
const GATE = fillet(
  [[-GO, ZG], [-GO, ZO], [GO, ZO], [GO, ZG], [GI, ZG], [GI, ZI], [-GI, ZI], [-GI, ZG]],
  [1, 5, 5, 1, 1, 3, 3, 1],
);

function mount({ stage, svg, read }, value) {
  const bag = disposer();
  const C = Cam(45, 0.5, 1.6);
  fit(C, [
    [-RP, -Y - PT, ZC], [L + RP, Y + PT, ZC], [0, -Y - PT, ZC + RP], [L, Y + PT, ZB],
    [LEGS[1], Y + PT, 0], [LEGS[0], Y + PT, 0], [XG, -GO, ZO], [XG, GO, ZO],
  ], 200, 166);
  const P = proj(C), front = facing(C);
  const g = mk("g", {}, svg);
  const path = (d, cls) => mk("path", { d, class: cls }, g);

  const side = rrect(-RP, ZB, L + RP, ZC + RP, RP, 14);
  const plate = (y) => poly(side.map((q) => P(q.u, y, q.v)));
  const disc = (x, y, r) => circ(r, 32).map((q) => P(x + q.u, y, ZC + q.v));
  const roller = (x) => path(poly(hull(disc(x, -Y, R).concat(disc(x, Y, R)))), "sil");
  const leg = (x, y) => {
    const [ring, inner] = rings(x - 3, y - 3, x + 3, y + 3, 2, 0.8);
    put(solid(g), prism(P, front, ring, inner, 0, ZB + 1));
  };
  const gateAt = (x, cls) => path(poly(GATE.map(([y, z]) => P(x, y, z))), cls);

  // Back to front: far legs and frame, the rollers, the bed under the slats,
  // the slats, near legs and frame, the axle hubs, and the gate over it all.
  LEGS.forEach((x) => leg(x, -Y - PT / 2));
  path(plate(-Y - PT), "lo");
  path(plate(-Y), "sil");
  roller(0);
  roller(L);
  path(poly([P(0, -Y, H - TH), P(L, -Y, H - TH), P(L, Y, H - TH), P(0, Y, H - TH)]), "fo");
  const slats = [];
  for (let k = 0; k < NL; k++) slats.push({ el: solid(g), x0: NaN, x1: NaN });
  LEGS.forEach((x) => leg(x, Y + PT / 2));
  path(plate(Y), "lo");
  path(plate(Y + PT), "sil");
  for (const x of [0, L]) path(poly(disc(x, Y + PT, 2.6)), "nf lo");
  gateAt(XG - GT / 2, "lo");
  const gate = gateAt(XG + GT / 2, "sil hi");

  // The phase starts with nine whole slats on the top run, the first about to go over the near roller.
  let p = L - 1, base = value, over = null, act = -1;
  const rate = spring(value);

  /** Slat k at the phase: its leading edge goes round the loop, and the top run shows the part between the axles. */
  function drawSlat(sl, k) {
    const s = (((p - k * SP) % LOOP) + LOOP) % LOOP;
    let x0 = Math.max(0, s - SL), x1 = Math.min(L, s);
    if (x1 - x0 < 1) x0 = x1 = 0;
    if (x0 === sl.x0 && x1 === sl.x1) return;
    sl.x0 = x0; sl.x1 = x1;
    if (x1 === 0) { put(sl.el, { sil: "", crease: "" }); return; }
    const [ring, inner] = rings(x0, -W2, x1, W2, 2, Math.min(1, (x1 - x0) / 2 - 0.1));
    put(sl.el, prism(P, front, ring, inner, H - TH, H));
  }

  /** The slot under the pointer, from where it lands on the belt's plane; -1 off the belt. */
  function pick() {
    if (!over) return -1;
    const [x, y] = over;
    if (x < 4 || x > L - 4 || Math.abs(y) > W2) return -1;
    return ((Math.floor((p - x) / SP) % NL) + NL) % NL;
  }

  function setActive(a) {
    if (a === act) return;
    if (act >= 0) slats[act].el.sil.classList.remove("hi");
    act = a;
    if (a >= 0) slats[a].el.sil.classList.add("hi");
    gate.classList.toggle("hi", a < 0);
    read.textContent = a < 0 ? "rest" : `slot ${a + 1} · 0`;
  }

  // The belt is ambient: it runs whenever the figure is on screen, and stands still for reduced motion.
  const B = register(stage, (dt) => {
    const still = reducedMotion();
    if (!still) { stepS(rate, dt); p = (p + rate.x * dt) % LOOP; }
    slats.forEach(drawSlat);
    setActive(pick());
    return !still;
  });
  bag.add(B.unregister);

  const retarget = () => { rate.t = pick() >= 0 ? base * SLOW : base; B.wake(); };
  bag.add(pointer(stage, {
    move: (pt) => { over = unproj(C, pt[0], pt[1], H); retarget(); },
    leave: () => { over = null; retarget(); },
  }));
  bag.add(() => svg.replaceChildren());

  return {
    set: (v) => { base = v; retarget(); },
    destroy: bag.dispose,
  };
}

hairline({
  name: "line",
  means: "An empty conveyor keeps running. Hover the belt to slow it and read a slot: every one holds nothing.",
  rules: [1, 4, 5, 7],
  range: [6, 14, 28],
  tour: [[206, 148], [259, 174], null],
  mount,
});
