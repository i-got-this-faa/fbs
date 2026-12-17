export const SITE_URL = 'https://fbs.faaa.me';
export const SITE_NAME = 'Fast Blob Storage';
export const SITE_DESCRIPTION =
  'FBS is a self-hosted, lightweight S3-compatible object storage engine built in Go. Designed for homelabs and single-node deployments.';

export type SitePage = {
  path: string;
  title: string;
  description: string;
};

export const STATIC_PAGES: SitePage[] = [
  {
    path: '/',
    title: 'Fast Blob Storage',
    description: 'Home page: self-hosted, single-node, S3-compatible object storage.'
  },
  {
    path: '/privacy/',
    title: 'Privacy',
    description: 'What FBS and this website do and do not record.'
  },
  {
    path: '/terms/',
    title: 'Terms',
    description: 'FBS license terms under the GNU GPL v3.'
  },
  {
    path: '/security/',
    title: 'Security',
    description: 'How to report a security vulnerability in fbs-core privately.'
  }
];
