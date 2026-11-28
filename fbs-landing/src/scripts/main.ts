import { initDocsDrawer, initDocsToc } from '../lib/docsClient';
import { initFooterDither } from '../lib/footerDither';
import { initHeroParticles } from '../lib/heroParticles';
import { initHeroShader } from '../lib/heroShader';
import { initCopyButtons, initHeaderNav } from '../lib/navigation';
import { initParallax } from '../lib/parallax';

function bootPage(): void {
  initHeaderNav();
  initDocsDrawer();
  initDocsToc();
  initCopyButtons();
  initParallax();
  initHeroShader();
  initHeroParticles();
  initFooterDither();
}

bootPage();
document.addEventListener('astro:page-load', bootPage);
