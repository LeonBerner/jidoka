/**
 * Rack: an empty rack cabinet. Four upright posts, a base and a top plate, and
 * six slots, each a pair of bare rails. The pointer's height along the rails
 * picks a place in the stack; the rails near it slide out of the front, the
 * farther the less, each slot on its own spring, and the slot under it takes
 * the bright edge. At rest one pair stands half out, waiting for a machine that
 * is not there. The slider is the reach, in slots.
 *
 * The pattern: a continuous field along one axis. The hit test solves the
 * pointer onto the two rail planes, which never move, so a rail sliding out
 * from under the pointer cannot change what it picked.
 */
const {
  Cam, clamp, facing, fit, lerp, prism, proj, rings, spring, stepS,
  disposer, mk, place, pointer, put, register, solid,
} = HL;

const N = 6, W = 72, D = 38, PW = 7, RW = 6, RT = 3, DZ = 14, Z0 = 11, H = 98, TT = 5, BH = 8, SMAX = 30;
const XL = PW, XR = W - PW - RW, Y0 = 2, Y1 = D - 1;
/** Slot k, counted from the top: the height of its rails' underside. */
const zOf = (k) => Z0 + (N - 1 - k) * DZ;
/** At rest: one pair half out and bright, a neighbour a little out, the rest home but not all flush. */
const REST = [0.06, 0, 0.58, 0.2, 0, 0.1], LIT = 2;

/** The share of the full slide at u reaches from the pointer: a raised cosine, 1 under it, 0 at the far end. */
const falloff = (u) => (u >= 1 ? 0 : 0.5 + 0.5 * Math.cos(Math.PI * u));

function mount({ stage, svg, read }, value) {
  const bag = disposer();
  let reach = value, at = null, lit = LIT;

  // Fitted to the rack with every rail all the way out, so no pose leaves the frame.
  const C = Cam(45, 0.5, 1.95);
  fit(C, [[-3, -3, -BH], [W + 3, D + 3, -BH], [W + 3, -3, -BH], [-3, D + 3, -BH], [-3, -3, H + TT],
    [XL, D + SMAX, zOf(N - 1)], [XR + RW, D + SMAX, zOf(N - 1)], [XL, D + SMAX, zOf(0) + RT]], 200, 166);
  const P = proj(C), front = facing(C);

  const g = mk("g", {}, svg);
  const block = (x0, y0, x1, y1, r, b, z0, z1) => {
    const [ring, inner] = rings(x0, y0, x1, y1, r, b);
    const s = solid(g);
    put(s, prism(P, front, ring, inner, z0, z1));
    return s;
  };
  /** A front post with its column of mounting holes, two to a slot, on the face that looks out of the rack. */
  const post = (x0) => {
    block(x0, D - PW, x0 + PW, D, 2, 1, 0, H);
    for (let z = Z0 - 4; z < H - 6; z += DZ / 2) place(mk("circle", { r: 1.5, class: "dot off" }, g), P(x0 + PW / 2, D, z));
  };

  // Back to front: everything on the far (−x) side of a rail plane before it, everything on the near side after.
  block(-3, -3, W + 3, D + 3, 5, 2, -BH, 0);
  block(0, 0, PW, PW, 2, 1, 0, H);
  post(0);
  const slots = [];
  for (let k = 0; k < N; k++) slots.push({ k, sp: spring(REST[k] * SMAX, { eps: 0.04 }), drawn: NaN });
  // Lower rails first: a rail above is nearer the eye than the one under it.
  const byHeight = slots.slice().reverse();
  for (const s of byHeight) s.left = solid(g);
  for (const s of byHeight) s.right = solid(g);
  block(W - PW, 0, W, PW, 2, 1, 0, H);
  post(W - PW);
  block(-3, -3, W + 3, D + 3, 4, 1.6, H, H + TT);

  function drawSlot(s) {
    const e = clamp(s.sp.x, 0, SMAX);
    if (e === s.drawn) return;
    s.drawn = e;
    const z = zOf(s.k);
    for (const [el, x0] of [[s.left, XL], [s.right, XR]]) {
      const [ring, inner] = rings(x0, Y0 + e, x0 + RW, Y1 + e, 2, 1);
      put(el, prism(P, front, ring, inner, z, z + RT));
    }
  }
  function light(k) {
    lit = k;
    slots.forEach((s) => { s.left.sil.classList.toggle("hi", s.k === k); s.right.sil.classList.toggle("hi", s.k === k); });
  }
  light(LIT);

  const B = register(stage, (dt) => {
    let moving = false;
    for (const s of slots) { if (stepS(s.sp, dt)) moving = true; drawSlot(s); }
    return moving;
  });
  bag.add(B.unregister);

  // The hit test. The two rail planes x = const never move; the pointer's sight line meets each at one height.
  const O = P(0, 0, 0), EX = [P(1, 0, 0)[0] - O[0], P(1, 0, 0)[1] - O[1]];
  const EY = [P(0, 1, 0)[0] - O[0], P(0, 1, 0)[1] - O[1]], EZ = [P(0, 0, 1)[0] - O[0], P(0, 0, 1)[1] - O[1]];
  const det = EY[0] * EZ[1] - EY[1] * EZ[0];
  const zOn = ([sx, sy], x) => { const q0 = sx - O[0] - x * EX[0], q1 = sy - O[1] - x * EX[1]; return (EY[0] * q1 - EY[1] * q0) / det; };
  // Left rails own the screen left of a, right rails right of b; between, the height blends from one plane to the other.
  const a = P(XL + RW, 0, 0)[0], b = P(XR, D, 0)[0];
  const sxMin = P(XL, D + SMAX, 0)[0] - 6, sxMax = P(W, 0, 0)[0] + 6;

  /** Where in the stack the pointer is, in slots from the top (continuous), or null off the rack. */
  function height(p) {
    if (p[0] < sxMin || p[0] > sxMax) return null;
    const t = clamp((p[0] - a) / (b - a), 0, 1);
    const z = lerp(zOn(p, XL + RW / 2), zOn(p, XR + RW / 2), t) - RT / 2;
    const f = (zOf(0) - z) / DZ;
    return f < -0.9 || f > N - 0.1 ? null : clamp(f, 0, N - 1);
  }

  function retarget() {
    for (const s of slots) s.sp.t = at === null ? REST[s.k] * SMAX : SMAX * falloff(Math.abs(s.k - at) / reach);
    const k = at === null ? LIT : Math.round(at);
    if (k !== lit) light(k);
    read.textContent = at === null ? "rest" : `slot ${k + 1} · 0`;
    B.wake();
  }

  bag.add(pointer(stage, {
    move: (p) => { at = height(p); retarget(); },
    leave: () => { at = null; retarget(); },
  }));
  bag.add(() => svg.replaceChildren());

  return {
    set: (v) => { reach = v; if (at !== null) retarget(); },
    destroy: bag.dispose,
  };
}

hairline({
  name: "rack",
  means: "An empty rack: the rails near the pointer slide out, the farther the less, and every slot they offer is bare.",
  rules: [1, 3, 5, 6],
  range: [1.4, 2.4, 3.6],
  tour: [[176, 110], [248, 217], null],
  mount,
});
