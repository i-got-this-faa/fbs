import type { APIRoute } from 'astro';
import { buildSitemapXml } from '../lib/seo';
import { SITE_URL } from '../lib/site';
import { getSitemapPages } from '../lib/siteIndex';

export const GET: APIRoute = () =>
  new Response(buildSitemapXml(getSitemapPages(), SITE_URL), {
    headers: { 'Content-Type': 'application/xml; charset=utf-8' }
  });
