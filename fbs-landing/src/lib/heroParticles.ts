import { sampleSceneBands } from './heroScene';
import { clamp, prefersReducedMotion } from './parallax';

type EmberKind = 'mote' | 'dust' | 'spark';

interface Ember {
  x: number;
  y: number;
  vx: number;
  vy: number;
  size: number;
  mass: number;
  life: number;
  maxLife: number;
  phase: number;
  flickerSpeed: number;
  depth: number;
  light: number;
  kind: EmberKind;
}

function createParticleSprite(size: number, stops: readonly (readonly [number, string])[]): HTMLCanvasElement {
  const sprite = document.createElement('canvas');
  sprite.width = size;
  sprite.height = size;
  const sctx = sprite.getContext('2d');
  if (!sctx) return sprite;

  const half = size / 2;
  const grad = sctx.createRadialGradient(half, half, 0, half, half, half);
  for (const [offset, color] of stops) grad.addColorStop(offset, color);

  sctx.fillStyle = grad;
  sctx.fillRect(0, 0, size, size);
  return sprite;
}

// Gaussian-ish centered random in [-1, 1] so dust clusters naturally along the stream
function gaussRand(): number {
  return (Math.random() + Math.random() + Math.random()) / 1.5 - 1;
}

function spawnEmber(width: number, height: number, scatter: boolean): Ember {
  const roll = Math.random();
  const kind: EmberKind = roll < 0.88 ? 'mote' : roll < 0.975 ? 'dust' : 'spark';
  const zone = kind === 'spark' ? 0.78 : Math.random();
  const inChasm = zone < 0.68;
  const t = inChasm ? 0.50 + gaussRand() * 0.46 : Math.random();
  const bands = sampleSceneBands(t, width / height);
  const scatterY = gaussRand();
  let y: number;
  let light: number;

  if (inChasm) {
    y = bands.ribbon + (bands.crest - bands.ribbon) * (0.55 + scatterY * 0.49);
    light = 0.84 + Math.random() * 0.16;
  } else if (zone < 0.85) {
    y = bands.crest - 0.02 + scatterY * 0.10;
    light = 0.54 + Math.random() * 0.34;
  } else if (zone < 0.94) {
    y = bands.ribbon - 0.025 + scatterY * 0.16;
    light = 0.29 + Math.random() * 0.34;
  } else {
    y = bands.foreground + scatterY * 0.18;
    light = 0.16 + Math.random() * 0.25;
  }

  const depth = 0.38 + Math.random() * 0.62;
  const size =
    kind === 'mote'
      ? (1.35 + Math.random() ** 2 * 2.55) * depth
      : kind === 'dust'
        ? (2.0 + Math.random() * 2.35) * depth
        : (2.5 + Math.random() * 2.2) * depth;

  const mass =
    kind === 'mote'
      ? 0.06 + Math.random() * 0.16
      : kind === 'dust'
        ? 0.18 + Math.random() * 0.28
        : 0.65 + Math.random() * 0.75;

  const baseSpeed = kind === 'spark' ? 23 + Math.random() * 52 : 6 + Math.random() * 19;
  const speed = baseSpeed * depth;
  const vx = speed * (0.72 + Math.random() * 0.5);
  const vy = -speed * (0.28 + Math.random() * 0.48) + (Math.random() - 0.5) * 10;

  const maxLife = kind === 'mote' ? 3.0 + Math.random() * 5.0 : 2.2 + Math.random() * 3.8;
  const life = scatter ? Math.random() * maxLife : 0;

  return {
    x: t * width,
    y: y * height,
    vx,
    vy,
    size,
    mass,
    life,
    maxLife,
    phase: Math.random() * Math.PI * 2,
    flickerSpeed: 1.4 + Math.random() * 4,
    depth,
    light,
    kind
  };
}

export function initHeroParticles(): void {
  const heroSection = document.querySelector<HTMLElement>('.hero-section');
  const canvas = document.querySelector<HTMLCanvasElement>('[data-hero-embers]');
  if (!heroSection || !canvas || canvas.dataset.embersBound === 'true') return;
  canvas.dataset.embersBound = 'true';

  const ctx = canvas.getContext('2d');
  if (!ctx) return;

  const pinpoint = createParticleSprite(16, [
    [0, '#fff8e6'],
    [0.31, 'rgba(255, 235, 196, 0.88)'],
    [0.61, 'rgba(255, 211, 147, 0.34)'],
    [1, 'rgba(255, 174, 90, 0)']
  ]);
  const bloom = createParticleSprite(48, [
    [0, 'rgba(255, 217, 155, 0.84)'],
    [0.21, 'rgba(255, 185, 104, 0.57)'],
    [0.49, 'rgba(255, 120, 40, 0.17)'],
    [1, 'rgba(255, 91, 22, 0)']
  ]);
  const reducedMotionQuery = window.matchMedia('(prefers-reduced-motion: reduce)');
  let isReducedMotion = prefersReducedMotion();
  let isVisible = true;
  let isDocumentHidden = document.hidden;
  let rafId = 0;
  let lastTimestamp = 0;
  let elapsedSec = 0;

  let width = 0;
  let height = 0;
  let dpr = 1;
  let scrollVelocity = 0;
  let lastScrollY = window.scrollY;

  const embers: Ember[] = [];

  const syncCount = (): void => {
    const target = Math.round(clamp(width * height / 585, 420, 1450));
    while (embers.length < target) {
      embers.push(spawnEmber(width, height, true));
    }
    if (embers.length > target) embers.length = target;
  };

  const resize = (): void => {
    const rect = canvas.getBoundingClientRect();
    const nextWidth = Math.max(Math.round(rect.width), 1);
    const nextHeight = Math.max(Math.round(rect.height), 1);
    const nextDpr = Math.min(window.devicePixelRatio || 1, 2);
    if (nextWidth === width && nextHeight === height && nextDpr === dpr) return;
    if (nextWidth !== width || nextHeight !== height) embers.length = 0;
    width = nextWidth;
    height = nextHeight;
    dpr = nextDpr;

    canvas.width = Math.round(width * dpr);
    canvas.height = Math.round(height * dpr);
    syncCount();
    draw(0);
  };

  const draw = (dt: number): void => {
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    ctx.clearRect(0, 0, width, height);

    const gravity = 43;
    const draftX = 8 + clamp(scrollVelocity * 0.08, -25, 45);
    const draftY = -12 - clamp(scrollVelocity * 0.14, -40, 60);
    const drag = Math.exp(-0.85 * dt);

    ctx.globalCompositeOperation = 'lighter';

    for (let i = 0; i < embers.length; i++) {
      const p = embers[i];
      if (!p) continue;

      if (dt > 0) {
        p.life += dt;
        if (p.life >= p.maxLife || p.x > width + 24 || p.x < -24 || p.y < -24 || p.y > height + 24) {
          embers[i] = spawnEmber(width, height, false);
          continue;
        }

        const turb =
          Math.sin(p.y * 0.009 + elapsedSec * 0.9 + p.phase) * 1.45 +
          Math.cos(p.x * 0.007 - elapsedSec * 0.7) * 1.15;
        const ax = (draftX + Math.cos(turb) * 18 * p.depth) * (1.15 - p.mass * 0.35);
        const ay = gravity * p.mass + (draftY + Math.sin(turb) * 15 * p.depth) * (1.1 - p.mass * 0.45);

        p.vx += ax * dt;
        p.vy += ay * dt;

        p.vx *= drag;
        p.vy *= drag;

        p.x += p.vx * dt;
        p.y += p.vy * dt;
      }

      const age = p.life / p.maxLife;
      const fadeIn = clamp(age / 0.14, 0, 1);
      const fadeOut = clamp((1 - age) / 0.36, 0, 1);
      const flicker = 0.78 + 0.22 * Math.sin(elapsedSec * p.flickerSpeed + p.phase);
      const alpha = fadeIn * fadeOut * flicker * (0.36 + 0.64 * p.depth) * p.light;
      if (alpha <= 0.015) continue;

      if (p.kind !== 'mote') {
        const diameter = p.size * (p.kind === 'spark' ? 4.3 : 2.7);
        ctx.globalAlpha = alpha * (p.kind === 'spark' ? 0.78 : 0.44);
        ctx.drawImage(bloom, p.x - diameter * 0.5, p.y - diameter * 0.5, diameter, diameter);
      }

      ctx.globalAlpha = alpha;
      const radius = p.size * 0.5;
      if (p.kind === 'spark') {
        const length = Math.min(Math.hypot(p.vx, p.vy) * 0.075, 6) * p.depth;
        ctx.save();
        ctx.translate(p.x, p.y);
        ctx.rotate(Math.atan2(p.vy, p.vx));
        ctx.drawImage(pinpoint, -radius - length, -radius, p.size + length, p.size);
        ctx.restore();
      } else {
        ctx.drawImage(pinpoint, p.x - radius, p.y - radius, p.size, p.size);
      }
    }

    ctx.globalAlpha = 1;
    ctx.globalCompositeOperation = 'source-over';
  };

  const stop = (): void => {
    if (rafId) {
      window.cancelAnimationFrame(rafId);
      rafId = 0;
    }
    lastTimestamp = 0;
  };

  const tick = (timestamp: number): void => {
    if (!isVisible || isDocumentHidden || isReducedMotion) {
      stop();
      return;
    }

    const dt = lastTimestamp > 0 ? Math.min((timestamp - lastTimestamp) / 1000, 0.05) : 0.016;
    lastTimestamp = timestamp;
    elapsedSec += dt;
    scrollVelocity *= Math.exp(-6 * dt);

    draw(dt);
    rafId = window.requestAnimationFrame(tick);
  };

  const start = (): void => {
    if (rafId || !isVisible || isDocumentHidden || isReducedMotion) return;
    lastTimestamp = 0;
    rafId = window.requestAnimationFrame(tick);
  };

  window.addEventListener(
    'scroll',
    () => {
      const nowY = window.scrollY;
      scrollVelocity = clamp((nowY - lastScrollY) * 14, -400, 400);
      lastScrollY = nowY;
    },
    { passive: true }
  );

  if ('IntersectionObserver' in window) {
    const observer = new IntersectionObserver(
      (entries) => {
        const entry = entries[0];
        isVisible = entry ? entry.isIntersecting : false;
        if (isVisible) start();
        else stop();
      },
      { threshold: 0 }
    );
    observer.observe(heroSection);
  }

  if ('ResizeObserver' in window) {
    let resizeRaf = 0;
    const ro = new ResizeObserver(() => {
      if (resizeRaf) window.cancelAnimationFrame(resizeRaf);
      resizeRaf = window.requestAnimationFrame(() => {
        resizeRaf = 0;
        resize();
      });
    });
    ro.observe(canvas);
  }

  document.addEventListener('visibilitychange', () => {
    isDocumentHidden = document.hidden;
    if (isDocumentHidden) stop();
    else start();
  });

  reducedMotionQuery.addEventListener('change', (event) => {
    isReducedMotion = event.matches;
    if (isReducedMotion) {
      stop();
      draw(0);
    } else {
      start();
    }
  });

  resize();
  start();
}
