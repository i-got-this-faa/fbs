import type { APIRoute } from 'astro';
import { buildLlmsTxt } from '../lib/seo';
import { SITE_URL } from '../lib/site';
import { getLlmsTxtInput } from '../lib/siteIndex';

export const GET: APIRoute = () =>
  new Response(buildLlmsTxt(getLlmsTxtInput(), SITE_URL), {
    headers: { 'Content-Type': 'text/plain; charset=utf-8' }
  });
