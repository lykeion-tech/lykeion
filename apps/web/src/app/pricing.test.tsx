import { renderToStaticMarkup } from 'react-dom/server';
import { expect, it } from 'vitest';
import Home from './page';
import Pricing from './pricing';
import SiteFooter from './site-footer';

const html = renderToStaticMarkup(<Pricing cta="/app/#/signin" />);

it('shows each plan with its price, size and where its button leads', () => {
  const cards = html.split('<h3>').slice(1);
  expect(cards).toHaveLength(4);
  for (const [i, parts] of [
    ['Researcher', 'Free', 'For one person', 'href="/app/#/signin">Get started'],
    ['Group', '$39', '$390 a year', 'Up to 5 people', 'href="/app/#/settings?tab=plan&amp;plan=group&amp;period=month">Get Group'],
    ['Lab', '$79', '$790 a year', 'Up to 10 people', 'href="/app/#/settings?tab=plan&amp;plan=lab&amp;period=month">Get Lab'],
    ['Enterprise', 'Custom', 'More than 10 people', 'href="/contact-sales/">Contact sales'],
  ].entries()) for (const part of parts) expect(cards[i]).toContain(part);
});

it('shows a cheaper yearly price and carries the choice to the button', () => {
  expect(html).toMatch(/<input type="radio"[^>]*checked=""[^>]*\/>Monthly/);
  const yearly = renderToStaticMarkup(<Pricing cta="/app/#/signin" startYearly />);
  expect(yearly).toMatch(/<input type="radio"[^>]*checked=""[^>]*\/>Yearly/);
  const cards = yearly.split('<h3>').slice(1);
  for (const [i, parts] of [
    ['Free', 'href="/app/#/signin">Get started'],
    ['$390</strong><span> a year', '$78 less than paying monthly', 'href="/app/#/settings?tab=plan&amp;plan=group&amp;period=year">Get Group'],
    ['$790</strong><span> a year', '$158 less than paying monthly', 'href="/app/#/settings?tab=plan&amp;plan=lab&amp;period=year">Get Lab'],
    ['Custom', 'href="/contact-sales/">Contact sales'],
  ].entries()) for (const part of parts) expect(cards[i]).toContain(part);
});

it('says what is not live yet and what a price leaves out', () => {
  for (const name of ['Phone app for your own server']) expect(html).toContain(`<li>${name} <em>Coming soon</em></li>`);
  expect(html.match(/Coming soon/g)).toHaveLength(1);
  expect(html).toContain('<li>Jev, no key needed</li>');
  expect(html).toContain('billed by their providers');
  expect(html).toContain('excluding tax');
  expect(html).toContain('<li>iPhone app</li>');
  expect(html).toContain('Prices in the App Store can differ.');
});

it('replaces the comparisons on the homepage and is linked from the footer', () => {
  const home = renderToStaticMarkup(<Home />);
  expect(home).toContain('id="pricing"');
  expect(home).not.toContain('id="comparisons"');
  expect(renderToStaticMarkup(<SiteFooter />)).toMatch(/href="\/#pricing"[^>]*>Pricing/);
});
