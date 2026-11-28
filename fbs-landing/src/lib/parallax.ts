export function clamp(value: number, min: number, max: number): number {
  return Math.min(max, Math.max(min, value));
}

export function prefersReducedMotion(): boolean {
  return window.matchMedia('(prefers-reduced-motion: reduce)').matches;
}

const HERO_VIDEO_SCROLL_FACTOR = 0.75;
const HERO_VIDEO_CONVERGE_EPSILON = 0.008;
const HERO_VIDEO_SEEK_THRESHOLD = 0.02;

export function initParallax(): void {
  const heroAnimA = document.querySelector<HTMLElement>('.anim-a');
  const heroAnimG = document.querySelector<HTMLElement>('.anim-g');
  const heroAnimE = document.querySelector<HTMLElement>('.anim-e');
  const heroMediaPanel = document.querySelector<HTMLElement>('.hero-media-panel');
  const heroSection = document.querySelector<HTMLElement>('.hero-section');
  const heroVideo = document.querySelector<HTMLVideoElement>('.hero-scroll-video');

  const footer = document.querySelector<HTMLElement>('[data-site-footer]');
  const footerPlatter = document.querySelector<SVGGraphicsElement>('.footer-platter');
  const footerPlatterOuter = document.querySelector<SVGGraphicsElement>('.footer-platter-outer');
  const footerArm = document.querySelector<SVGGraphicsElement>('.footer-arm');
  const footerGridLayer = document.querySelector<HTMLElement>('.footer-layer-grid');
  const footerHardwareLayer = document.querySelector<HTMLElement>('.footer-layer-hardware');

  if (!heroSection && !footer) return;

  const reducedMotionQuery = window.matchMedia('(prefers-reduced-motion: reduce)');
  let isReducedMotion = reducedMotionQuery.matches;
  let isHeroVisible = true;
  let targetHeroVideoTime = 0;
  let currentHeroVideoTime = 0;
  let scrollFrame = 0;
  let smoothingFrame = 0;

  const getHeroProgress = (): number => {
    if (!heroSection) return 0;
    const heroTop = heroSection.offsetTop;
    const heroScrollDistance = Math.max(heroSection.offsetHeight * HERO_VIDEO_SCROLL_FACTOR, 1);
    return clamp((window.scrollY - heroTop) / heroScrollDistance, 0, 1);
  };

  const updateHeroMediaPanel = (): void => {
    if (!heroMediaPanel || !heroSection) return;
    const rect = heroSection.getBoundingClientRect();
    const topClip = clamp(rect.top, 0, window.innerHeight);
    const bottomClip = clamp(window.innerHeight - rect.bottom, 0, window.innerHeight);
    const visible = rect.bottom > 0 && rect.top < window.innerHeight;
    isHeroVisible = visible;

    heroMediaPanel.style.clipPath = `inset(${topClip}px 0 ${bottomClip}px 0)`;
    heroMediaPanel.style.visibility = visible ? 'visible' : 'hidden';
  };

  const stepHeroVideo = (): boolean => {
    if (
      !heroVideo ||
      !isHeroVisible ||
      isReducedMotion ||
      !Number.isFinite(heroVideo.duration) ||
      heroVideo.duration <= 0
    ) {
      return false;
    }

    const delta = targetHeroVideoTime - currentHeroVideoTime;
    if (Math.abs(delta) <= HERO_VIDEO_CONVERGE_EPSILON) {
      currentHeroVideoTime = targetHeroVideoTime;
      if (Math.abs(heroVideo.currentTime - currentHeroVideoTime) > HERO_VIDEO_SEEK_THRESHOLD) {
        heroVideo.currentTime = currentHeroVideoTime;
      }
      return false;
    }

    currentHeroVideoTime += delta * 0.34;
    if (Math.abs(heroVideo.currentTime - currentHeroVideoTime) > HERO_VIDEO_SEEK_THRESHOLD) {
      heroVideo.currentTime = currentHeroVideoTime;
    }
    return true;
  };

  const stopVideoSmoothing = (): void => {
    if (smoothingFrame) {
      window.cancelAnimationFrame(smoothingFrame);
      smoothingFrame = 0;
    }
  };

  const runVideoSmoothing = (): void => {
    smoothingFrame = 0;
    if (stepHeroVideo()) {
      smoothingFrame = window.requestAnimationFrame(runVideoSmoothing);
    }
  };

  const ensureVideoSmoothing = (): void => {
    if (smoothingFrame || !isHeroVisible || isReducedMotion) return;
    smoothingFrame = window.requestAnimationFrame(runVideoSmoothing);
  };

  const resetTransforms = (): void => {
    if (heroAnimA) heroAnimA.style.transform = '';
    if (heroAnimG) heroAnimG.style.transform = '';
    if (heroAnimE) heroAnimE.style.transform = '';
    if (footerGridLayer) footerGridLayer.style.transform = '';
    if (footerHardwareLayer) footerHardwareLayer.style.transform = '';
    if (footerPlatter) footerPlatter.setAttribute('transform', 'rotate(12 500 500)');
    if (footerPlatterOuter) footerPlatterOuter.setAttribute('transform', 'rotate(-8 500 500)');
    if (footerArm) footerArm.setAttribute('transform', 'rotate(-10 1020 500)');
  };

  const getFooterRevealProgress = (): number => {
    if (!footer) return 0;
    const footerHeight = Math.max(footer.offsetHeight, 1);
    const maxScroll = Math.max(document.documentElement.scrollHeight - window.innerHeight, 0);
    const remaining = Math.max(0, maxScroll - window.scrollY);
    return clamp(1 - remaining / footerHeight, 0, 1);
  };

  const updateParallax = (): void => {
    updateHeroMediaPanel();

    if (isReducedMotion) {
      stopVideoSmoothing();
      resetTransforms();
      return;
    }

    const scrollY = window.scrollY;
    if (isHeroVisible) {
      if (heroAnimA) heroAnimA.style.transform = `translateY(-${scrollY * 0.05}px)`;
      if (heroAnimG) heroAnimG.style.transform = `translateY(-${scrollY * 0.125}px)`;
      if (heroAnimE) heroAnimE.style.transform = `translateY(-${scrollY * 0.225}px)`;

      if (heroVideo && Number.isFinite(heroVideo.duration) && heroVideo.duration > 0) {
        targetHeroVideoTime = heroVideo.duration * getHeroProgress();
        ensureVideoSmoothing();
      }
    } else {
      stopVideoSmoothing();
    }

    if (footer) {
      const progress = getFooterRevealProgress();
      const inv = 1 - progress;

      if (footerGridLayer) {
        footerGridLayer.style.transform = `translate3d(0, ${(inv * 28).toFixed(1)}px, 0)`;
      }
      if (footerHardwareLayer) {
        footerHardwareLayer.style.transform = `translate3d(0, ${(inv * 56).toFixed(1)}px, 0) scale(${(0.95 + progress * 0.05).toFixed(4)})`;
      }
      if (footerPlatter) {
        footerPlatter.setAttribute('transform', `rotate(${(12 + progress * 420).toFixed(2)} 500 500)`);
      }
      if (footerPlatterOuter) {
        footerPlatterOuter.setAttribute('transform', `rotate(${(-8 - progress * 140).toFixed(2)} 500 500)`);
      }
      if (footerArm) {
        footerArm.setAttribute('transform', `rotate(${(-18 + progress * 42).toFixed(2)} 1020 500)`);
      }
    }
  };

  const requestParallaxUpdate = (): void => {
    if (scrollFrame) return;
    scrollFrame = window.requestAnimationFrame(() => {
      scrollFrame = 0;
      updateParallax();
    });
  };

  if (heroSection && 'IntersectionObserver' in window) {
    const heroObserver = new IntersectionObserver(
      (entries) => {
        const entry = entries[0];
        isHeroVisible = entry ? entry.isIntersecting : false;
        if (!isHeroVisible) {
          stopVideoSmoothing();
        } else {
          requestParallaxUpdate();
        }
      },
      { threshold: 0 }
    );
    heroObserver.observe(heroSection);
  }

  reducedMotionQuery.addEventListener('change', (event) => {
    isReducedMotion = event.matches;
    updateParallax();
  });

  window.addEventListener('scroll', requestParallaxUpdate, { passive: true });
  window.addEventListener('resize', requestParallaxUpdate, { passive: true });

  heroVideo?.addEventListener(
    'loadedmetadata',
    () => {
      currentHeroVideoTime = heroVideo.currentTime;
      updateParallax();
    },
    { once: true }
  );

  updateParallax();
}
