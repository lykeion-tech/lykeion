import { absoluteUrl, githubUrl, siteDescription, siteName, siteUrl } from '../seo';

const organization = `${siteUrl}/#organization`;
const application = `${siteUrl}/#application`;

// Structured data for the home page. Facts come from the README: open source (AGPL-3.0), web app plus a
// macOS and Linux desktop app.
const graph = {
  '@context': 'https://schema.org',
  '@graph': [
    {
      '@type': 'Organization',
      '@id': organization,
      name: siteName,
      url: `${siteUrl}/`,
      logo: absoluteUrl('/lykeion.svg'),
      description: siteDescription,
      sameAs: [githubUrl],
    },
    {
      '@type': 'WebSite',
      '@id': `${siteUrl}/#website`,
      name: siteName,
      url: `${siteUrl}/`,
      publisher: { '@id': organization },
    },
    {
      '@type': ['SoftwareApplication', 'WebApplication'],
      '@id': application,
      name: siteName,
      url: `${siteUrl}/`,
      description: siteDescription,
      applicationCategory: 'Scientific research software',
      operatingSystem: 'Web, macOS, Linux',
      downloadUrl: `${siteUrl}/download/`,
      license: 'https://www.gnu.org/licenses/agpl-3.0.html',
      publisher: { '@id': organization },
      sameAs: [githubUrl],
      isBasedOn: { '@id': `${githubUrl}#source` },
    },
    {
      '@type': 'SoftwareSourceCode',
      '@id': `${githubUrl}#source`,
      name: `${siteName} (open source)`,
      description: 'The source code of Lykeion, released as free software under the GNU Affero General Public License, version 3.',
      codeRepository: githubUrl,
      license: 'https://www.gnu.org/licenses/agpl-3.0.html',
      targetProduct: { '@id': application },
      author: { '@id': organization },
    },
  ],
};

export default function JsonLd() {
  // "<" is escaped so no string in the graph can close the script element.
  const json = JSON.stringify(graph).replace(/</g, '\\u003c');
  return <script type="application/ld+json" dangerouslySetInnerHTML={{ __html: json }} />;
}
