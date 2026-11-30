let headerNavController: AbortController | null = null;

export function initHeaderNav(): void {
  const toggleButton = document.querySelector<HTMLButtonElement>('[data-mobile-nav-toggle]');
  const drawer = document.querySelector<HTMLElement>('[data-mobile-nav-drawer]');
  if (!toggleButton || !drawer) {
    headerNavController?.abort();
    headerNavController = null;
    return;
  }
  if (toggleButton.dataset.navBound === 'true') return;
  toggleButton.dataset.navBound = 'true';

  headerNavController?.abort();
  const controller = new AbortController();
  headerNavController = controller;
  const { signal } = controller;

  const openIcon = toggleButton.querySelector<HTMLElement>('[data-icon-open]');
  const closeIcon = toggleButton.querySelector<HTMLElement>('[data-icon-close]');

  const setOpen = (open: boolean): void => {
    toggleButton.setAttribute('aria-expanded', open ? 'true' : 'false');
    drawer.hidden = !open;
    if (openIcon) openIcon.hidden = open;
    if (closeIcon) closeIcon.hidden = !open;
  };

  toggleButton.addEventListener(
    'click',
    () => {
      const isOpen = toggleButton.getAttribute('aria-expanded') === 'true';
      setOpen(!isOpen);
    },
    { signal }
  );

  drawer.addEventListener(
    'click',
    (event) => {
      const target = event.target;
      if (target instanceof HTMLElement && target.closest('a')) {
        setOpen(false);
      }
    },
    { signal }
  );

  document.addEventListener(
    'keydown',
    (event) => {
      if (event.key === 'Escape' && toggleButton.getAttribute('aria-expanded') === 'true') {
        setOpen(false);
        toggleButton.focus();
      }
    },
    { signal }
  );

  window.addEventListener(
    'resize',
    () => {
      if (window.innerWidth >= 768 && toggleButton.getAttribute('aria-expanded') === 'true') {
        setOpen(false);
      }
    },
    { passive: true, signal }
  );

  document.addEventListener(
    'astro:before-swap',
    () => {
      if (headerNavController === controller) {
        headerNavController.abort();
        headerNavController = null;
      }
    },
    { once: true, signal }
  );
}

export function initCopyButtons(): void {
  const buttons = Array.from(document.querySelectorAll<HTMLButtonElement>('[data-copy-target], [data-copy-text]'));

  for (const button of buttons) {
    if (button.dataset.copyBound === 'true') continue;
    button.dataset.copyBound = 'true';

    const copyIcon = button.querySelector<HTMLElement>('[data-copy-icon]');
    const checkIcon = button.querySelector<HTMLElement>('[data-check-icon]');
    const label = button.querySelector<HTMLElement>('[data-copy-label]');
    let resetTimer = 0;

    button.addEventListener('click', async () => {
      let text = button.dataset.copyText ?? '';
      if (!text && button.dataset.copyTarget) {
        const targetEl = document.querySelector<HTMLElement>(button.dataset.copyTarget);
        text = targetEl?.innerText ?? '';
      }
      if (!text) return;

      try {
        await navigator.clipboard.writeText(text.trim());
      } catch {
        return;
      }

      if (copyIcon) copyIcon.hidden = true;
      if (checkIcon) checkIcon.hidden = false;
      if (label) label.textContent = 'Copied';
      button.dataset.copied = 'true';

      if (resetTimer) window.clearTimeout(resetTimer);
      resetTimer = window.setTimeout(() => {
        if (copyIcon) copyIcon.hidden = false;
        if (checkIcon) checkIcon.hidden = true;
        if (label) label.textContent = 'Copy';
        delete button.dataset.copied;
      }, 1500);
    });
  }
}
