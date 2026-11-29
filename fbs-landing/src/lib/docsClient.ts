let tocCleanup: (() => void) | null = null;
let drawerCleanup: (() => void) | null = null;

export function initDocsDrawer(): void {
  drawerCleanup?.();
  drawerCleanup = null;

  const toggleButton = document.querySelector<HTMLButtonElement>('[data-docs-drawer-toggle]');
  const panel = document.querySelector<HTMLElement>('[data-docs-drawer-panel]');
  const chevron = toggleButton?.querySelector<HTMLElement>('[data-docs-drawer-chevron]');
  if (!toggleButton || !panel) return;

  const setOpen = (open: boolean): void => {
    toggleButton.setAttribute('aria-expanded', open ? 'true' : 'false');
    panel.hidden = !open;
    chevron?.classList.toggle('rotate-180', open);
  };

  const onToggleClick = (): void => {
    const isOpen = toggleButton.getAttribute('aria-expanded') === 'true';
    setOpen(!isOpen);
  };

  const onPanelClick = (event: MouseEvent): void => {
    const target = event.target;
    if (target instanceof HTMLElement && target.closest('a')) {
      setOpen(false);
    }
  };

  const onKeyDown = (event: KeyboardEvent): void => {
    if (event.key === 'Escape' && toggleButton.getAttribute('aria-expanded') === 'true') {
      setOpen(false);
      toggleButton.focus();
    }
  };

  toggleButton.addEventListener('click', onToggleClick);
  panel.addEventListener('click', onPanelClick);
  document.addEventListener('keydown', onKeyDown);

  drawerCleanup = () => {
    toggleButton.removeEventListener('click', onToggleClick);
    panel.removeEventListener('click', onPanelClick);
    document.removeEventListener('keydown', onKeyDown);
  };
}

export function initDocsToc(): void {
  tocCleanup?.();
  tocCleanup = null;

  const tocLinks = Array.from(document.querySelectorAll<HTMLElement>('[data-toc-link]'));
  if (tocLinks.length === 0) return;

  const headings = tocLinks
    .map((link) => {
      const id = link.getAttribute('data-toc-link');
      return id ? document.getElementById(id) : null;
    })
    .filter((heading): heading is HTMLElement => heading !== null);

  if (headings.length === 0) return;

  const setActiveTocLink = (activeId: string): void => {
    for (const link of tocLinks) {
      link.classList.toggle('is-active', link.getAttribute('data-toc-link') === activeId);
    }

    const activeLink = tocLinks.find((link) => link.getAttribute('data-toc-link') === activeId);
    activeLink?.scrollIntoView({ block: 'nearest' });
  };

  const updateActiveTocLink = (): void => {
    const documentElement = document.documentElement;
    const remainingScroll = Math.max(0, documentElement.scrollHeight - window.scrollY - window.innerHeight);
    const normalActivationLine = Math.min(window.innerHeight * 0.35, 280);
    const endActivationLine = Math.max(normalActivationLine, window.innerHeight - 40);
    const endZone = Math.min(Math.max(window.innerHeight * 0.45, 320), 520);
    const endProgress = 1 - Math.min(remainingScroll / endZone, 1);
    const activationLine = normalActivationLine + (endActivationLine - normalActivationLine) * endProgress;

    let activeHeading = headings[0];
    for (const heading of headings) {
      if (heading.getBoundingClientRect().top <= activationLine) {
        activeHeading = heading;
      } else {
        break;
      }
    }

    if (activeHeading) {
      setActiveTocLink(activeHeading.id);
    }
  };

  let ticking = false;
  const requestTocUpdate = (): void => {
    if (ticking) return;
    ticking = true;
    window.requestAnimationFrame(() => {
      updateActiveTocLink();
      ticking = false;
    });
  };

  updateActiveTocLink();
  window.addEventListener('scroll', requestTocUpdate, { passive: true });
  window.addEventListener('resize', requestTocUpdate, { passive: true });
  window.addEventListener('hashchange', requestTocUpdate);

  tocCleanup = () => {
    window.removeEventListener('scroll', requestTocUpdate);
    window.removeEventListener('resize', requestTocUpdate);
    window.removeEventListener('hashchange', requestTocUpdate);
  };
}
