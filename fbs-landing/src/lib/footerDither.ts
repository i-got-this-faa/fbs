// Interactive ordered 4x4 Bayer dither renderer for the monumental FBS footer wordmark.
// Renders crisp square industrial cells sampled from the loaded display font,
// lifts the trailing O, Y, and ! letters upward on scroll reveal,
// snaps cells ON (accent) / OFF (dithered void) on pointer hover and click,
// runs a quiet periodic diagonal telemetry sweep when visible, and pauses
// automatically offscreen, in hidden tabs, or under prefers-reduced-motion.

import { clamp, prefersReducedMotion } from './parallax';

interface DitherCell {
  x: number;
  y: number;
  nx: number;
  ny: number;
  size: number;
  threshold: number;
  level: number;
  liftWeight: number;
}

interface DitherRipple {
  x: number;
  y: number;
  radius: number;
  strength: number;
}

const BAYER_4X4: readonly (readonly number[])[] = [
  [0, 8, 2, 10],
  [12, 4, 14, 6],
  [3, 11, 1, 9],
  [15, 7, 13, 5]
];

const AMBIENT_CYCLE_SEC = 6.8;
const AMBIENT_SWEEP_SEC = 1.9;
const BASE_COLOR = '#dcdcdc';
const ACCENT_COLOR = '#ff3300';

function bayerThreshold(col: number, row: number): number {
  const r = ((row % 4) + 4) % 4;
  const c = ((col % 4) + 4) % 4;
  return ((BAYER_4X4[r]?.[c] ?? 0) + 0.5) / 16;
}

function proximityFalloff(distance: number, radius: number): number {
  if (radius <= 0 || distance >= radius) return 0;
  const linear = 1 - Math.max(0, distance) / radius;
  return linear * linear;
}

function ambientSweepStrength(nx: number, ny: number, timeSec: number): number {
  const phase = ((timeSec % AMBIENT_CYCLE_SEC) + AMBIENT_CYCLE_SEC) % AMBIENT_CYCLE_SEC;
  if (phase > AMBIENT_SWEEP_SEC) return 0;
  const sweepPos = -0.2 + (phase / AMBIENT_SWEEP_SEC) * 1.45;
  const diag = nx + ny * 0.2;
  const dist = Math.abs(diag - sweepPos);
  if (dist >= 0.13) return 0;
  const band = 1 - dist / 0.13;
  return band * band;
}

export function initFooterDither(): void {
  const container = document.querySelector<HTMLElement>('[data-footer-dither]');
  const canvas = container?.querySelector<HTMLCanvasElement>('[data-footer-dither-canvas]');
  const footer = document.querySelector<HTMLElement>('[data-site-footer]');
  if (!container || !canvas) return;

  const ctx = canvas.getContext('2d');
  if (!ctx) return;

  const text = container.dataset.wordmark ?? 'DEPLOY!';
  const reducedMotionQuery = window.matchMedia('(prefers-reduced-motion: reduce)');
  let isReducedMotion = prefersReducedMotion();

  let width = 0;
  let height = 0;
  let dpr = 1;
  let maxLiftPx = 0;
  let cells: DitherCell[] = [];
  let isVisible = false;
  let isDocumentHidden = document.hidden;
  let rafId = 0;
  let lastTimestamp = 0;
  let elapsedSec = 0;

  let targetReveal = 0;
  let currentReveal = 0;

  let pointerActive = false;
  let pointerX = 0;
  let pointerY = 0;
  const ripples: DitherRipple[] = [];

  const getFooterRevealProgress = (): number => {
    if (!footer) return 1;
    const footerHeight = Math.max(footer.offsetHeight, 1);
    const maxScroll = Math.max(document.documentElement.scrollHeight - window.innerHeight, 0);
    if (maxScroll <= 0) return 1;
    const remaining = Math.max(0, maxScroll - window.scrollY);
    return clamp(1 - remaining / footerHeight, 0, 1);
  };

  const sampleCells = (): void => {
    const rect = container.getBoundingClientRect();
    const nextWidth = Math.max(Math.round(rect.width), 280);
    const nextHeight = Math.max(Math.round(rect.height), 120);

    width = nextWidth;
    height = nextHeight;
    dpr = Math.min(window.devicePixelRatio || 1, 2);

    canvas.width = Math.round(width * dpr);
    canvas.height = Math.round(height * dpr);
    canvas.style.width = `${width}px`;
    canvas.style.height = `${height}px`;

    const offscreen = document.createElement('canvas');
    offscreen.width = width;
    offscreen.height = height;
    const offCtx = offscreen.getContext('2d', { willReadFrequently: true });
    if (!offCtx) return;

    // Reserve top headroom so O, Y, and ! can rise cleanly on scroll without clipping
    const fontStack = "'NeueMontreal', 'Inter', system-ui, sans-serif";
    let fontSize = Math.min(height * 0.62, width * 0.22);
    offCtx.font = `900 ${fontSize}px ${fontStack}`;
    const measured = offCtx.measureText(text).width;
    if (measured > width * 0.94 && measured > 0) {
      fontSize *= (width * 0.94) / measured;
    }

    offCtx.clearRect(0, 0, width, height);
    offCtx.fillStyle = '#ffffff';
    offCtx.font = `900 ${fontSize}px ${fontStack}`;
    offCtx.textAlign = 'center';
    offCtx.textBaseline = 'middle';

    const baselineY = height * 0.67;
    maxLiftPx = Math.min(height * 0.32, fontSize * 0.56);
    offCtx.fillText(text, width / 2, baselineY);

    // Measure letter boundaries for the staggered DEPLOY! rise (O -> Y -> !)
    const totalW = offCtx.measureText(text).width;
    const startX = (width - totalW) / 2;
    const isDeployWordmark = text === 'DEPLOY!';
    const xAfterDEPL = isDeployWordmark ? startX + offCtx.measureText('DEPL').width : width;
    const xAfterO = isDeployWordmark ? startX + offCtx.measureText('DEPLO').width : width;
    const xAfterY = isDeployWordmark ? startX + offCtx.measureText('DEPLOY').width : width;

    const imageData = offCtx.getImageData(0, 0, width, height).data;
    const step = width < 480 ? 5 : width < 900 ? 6 : 7;
    const cellSize = Math.max(step - 1.5, 3);
    const nextCells: DitherCell[] = [];

    for (let row = 0, y = Math.floor(step / 2); y < height; row++, y += step) {
      for (let col = 0, x = Math.floor(step / 2); x < width; col++, x += step) {
        const alpha = imageData[(y * width + x) * 4 + 3] ?? 0;
        if (alpha > 110) {
          let liftWeight = 0;
          if (isDeployWordmark) {
            if (x >= xAfterY) {
              liftWeight = 1;
            } else if (x >= xAfterO) {
              liftWeight = 0.66;
            } else if (x >= xAfterDEPL) {
              liftWeight = 0.33;
            }
          }

          nextCells.push({
            x,
            y,
            nx: x / width,
            ny: y / height,
            size: cellSize,
            threshold: bayerThreshold(col, row),
            level: 0,
            liftWeight
          });
        }
      }
    }

    cells = nextCells;
    targetReveal = isReducedMotion ? 0 : getFooterRevealProgress();
    currentReveal = targetReveal;
    drawFrame(0);
  };

  const drawFrame = (dtSec: number): void => {
    ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    ctx.clearRect(0, 0, width, height);

    if (isReducedMotion) {
      currentReveal = 0;
    } else if (dtSec > 0) {
      const revealLerp = Math.min(1, dtSec * 12);
      currentReveal += (targetReveal - currentReveal) * revealLerp;
      if (Math.abs(targetReveal - currentReveal) < 0.001) {
        currentReveal = targetReveal;
      }
    }

    const hoverRadius = Math.max(width * 0.14, 72);
    const decayRate = dtSec > 0 ? Math.min(1, dtSec * 7.5) : 1;
    const attackRate = dtSec > 0 ? Math.min(1, dtSec * 16) : 1;

    for (let i = ripples.length - 1; i >= 0; i--) {
      const ripple = ripples[i];
      if (!ripple) continue;
      ripple.radius += dtSec * Math.max(width * 0.72, 340);
      ripple.strength = Math.max(0, ripple.strength - dtSec * 1.45);
      if (ripple.strength <= 0.01) {
        ripples.splice(i, 1);
      }
    }

    for (const cell of cells) {
      const drawY = cell.y - cell.liftWeight * maxLiftPx * currentReveal;
      let targetLevel = 0;

      if (!isReducedMotion) {
        if (pointerActive) {
          const dist = Math.hypot(cell.x - pointerX, drawY - pointerY);
          targetLevel = Math.max(targetLevel, proximityFalloff(dist, hoverRadius) * 1.15);
        }

        for (const ripple of ripples) {
          const dist = Math.abs(Math.hypot(cell.x - ripple.x, drawY - ripple.y) - ripple.radius);
          const ringWidth = Math.max(width * 0.06, 36);
          if (dist < ringWidth) {
            const band = 1 - dist / ringWidth;
            targetLevel = Math.max(targetLevel, band * ripple.strength * 1.05);
          }
        }

        const sweep = ambientSweepStrength(cell.nx, cell.ny, elapsedSec);
        if (sweep > 0) {
          targetLevel = Math.max(targetLevel, sweep * 0.42);
        }
      }

      const rate = targetLevel > cell.level ? attackRate : decayRate;
      cell.level += (targetLevel - cell.level) * rate;
      if (cell.level < 0.005) cell.level = 0;

      const half = cell.size / 2;
      if (cell.level <= 0.04) {
        ctx.fillStyle = BASE_COLOR;
        ctx.fillRect(cell.x - half, drawY - half, cell.size, cell.size);
      } else if (cell.level < cell.threshold) {
        ctx.fillStyle = ACCENT_COLOR;
        ctx.fillRect(cell.x - half, drawY - half, cell.size, cell.size);
      }
    }
  };

  const stopLoop = (): void => {
    if (rafId) {
      window.cancelAnimationFrame(rafId);
      rafId = 0;
    }
    lastTimestamp = 0;
  };

  const tick = (timestamp: number): void => {
    if (!isVisible || isDocumentHidden || isReducedMotion) {
      stopLoop();
      return;
    }

    const dtSec = lastTimestamp > 0 ? Math.min((timestamp - lastTimestamp) / 1000, 0.05) : 0.016;
    lastTimestamp = timestamp;
    elapsedSec += dtSec;

    drawFrame(dtSec);
    rafId = window.requestAnimationFrame(tick);
  };

  const startLoop = (): void => {
    if (rafId || !isVisible || isDocumentHidden || isReducedMotion) return;
    lastTimestamp = 0;
    rafId = window.requestAnimationFrame(tick);
  };

  const updatePointer = (event: PointerEvent): void => {
    const rect = canvas.getBoundingClientRect();
    pointerX = event.clientX - rect.left;
    pointerY = event.clientY - rect.top;
    pointerActive = true;
    startLoop();
  };

  const handleScroll = (): void => {
    if (isReducedMotion) return;
    targetReveal = getFooterRevealProgress();
    startLoop();
  };

  window.addEventListener('scroll', handleScroll, { passive: true });
  window.addEventListener('resize', handleScroll, { passive: true });

  container.addEventListener('pointermove', updatePointer, { passive: true });
  container.addEventListener('pointerenter', updatePointer, { passive: true });
  container.addEventListener('pointerleave', () => {
    pointerActive = false;
  });
  container.addEventListener('pointerdown', (event: PointerEvent) => {
    if (isReducedMotion) return;
    const rect = canvas.getBoundingClientRect();
    ripples.push({
      x: event.clientX - rect.left,
      y: event.clientY - rect.top,
      radius: 10,
      strength: 1
    });
    startLoop();
  });

  if ('IntersectionObserver' in window) {
    const observer = new IntersectionObserver(
      (entries) => {
        const entry = entries[0];
        isVisible = entry ? entry.isIntersecting : false;
        if (isVisible) {
          targetReveal = isReducedMotion ? 0 : getFooterRevealProgress();
          startLoop();
        } else {
          stopLoop();
        }
      },
      { threshold: 0.01 }
    );
    observer.observe(container);
  } else {
    isVisible = true;
  }

  document.addEventListener('visibilitychange', () => {
    isDocumentHidden = document.hidden;
    if (isDocumentHidden) {
      stopLoop();
    } else {
      startLoop();
    }
  });

  reducedMotionQuery.addEventListener('change', (event) => {
    isReducedMotion = event.matches;
    if (isReducedMotion) {
      stopLoop();
      pointerActive = false;
      ripples.length = 0;
      targetReveal = 0;
      currentReveal = 0;
      for (const cell of cells) cell.level = 0;
      drawFrame(0);
    } else {
      targetReveal = getFooterRevealProgress();
      startLoop();
    }
  });

  if ('ResizeObserver' in window) {
    let resizeRaf = 0;
    const resizeObserver = new ResizeObserver(() => {
      if (resizeRaf) window.cancelAnimationFrame(resizeRaf);
      resizeRaf = window.requestAnimationFrame(() => {
        resizeRaf = 0;
        sampleCells();
      });
    });
    resizeObserver.observe(container);
  }

  sampleCells();
  if ('fonts' in document) {
    document.fonts.ready.then(() => {
      sampleCells();
    });
  }
}
