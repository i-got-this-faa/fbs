import { initDocsDrawer, initDocsToc } from '../lib/docsClient';
import { initFooterDither } from '../lib/footerDither';
import { initCopyButtons, initHeaderNav } from '../lib/navigation';
import { initParallax } from '../lib/parallax';

function bootPage(): void {
  initHeaderNav();
  initDocsDrawer();
  initDocsToc();
  initCopyButtons();
  initParallax();
  initFooterDither();
}

bootPage();
document.addEventListener('astro:page-load', bootPage);
