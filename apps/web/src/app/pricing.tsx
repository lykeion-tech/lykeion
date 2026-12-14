'use client';

import { useState } from 'react';

// Prices are flat per workspace, in US dollars, excluding tax. A year costs ten months.
// `soon` marks what isn't live yet: remove it only when people can use that line.
type Feature = string | { soon: string };

export const plans: { name: string; price: string; monthly?: number; people: string; features: Feature[]; action: string; href?: string }[] = [
  { name: 'Researcher', price: 'Free', people: 'For one person', features: ['Full studies, all four stages', 'Autoresearch and Coresearch', 'Slack and GitHub', 'Jev with your own key'], action: 'Get started' },
  { name: 'Group', price: '$39', monthly: 39, people: 'Up to 5 people', features: ['Everything in Researcher', 'One shared workspace', 'iPhone app'], action: 'Get Group', href: '/app/#/settings?tab=plan&plan=group' },
  { name: 'Lab', price: '$79', monthly: 79, people: 'Up to 10 people', features: ['Everything in Group', 'Jev, no key needed', 'Priority support'], action: 'Get Lab', href: '/app/#/settings?tab=plan&plan=lab' },
  { name: 'Enterprise', price: 'Custom', people: 'More than 10 people', features: ['Everything in Lab', { soon: 'Phone app for your own server' }, 'Commercial licence', 'Setup help'], action: 'Contact sales', href: '/contact-sales/' },
];

export default function Pricing({ cta, startYearly = false }: { cta: string; startYearly?: boolean }) {
  const [yearly, setYearly] = useState(startYearly);
  return <section className="pricing wrap" id="pricing">
    <div className="center-title"><h2>Start free. Pay when your lab grows.</h2></div>
    <fieldset className="pricing-period">
      <legend>Billing period</legend>
      <label><input type="radio" name="period" checked={!yearly} onChange={() => setYearly(false)}/>Monthly</label>
      <label><input type="radio" name="period" checked={yearly} onChange={() => setYearly(true)}/>Yearly <span>2 months free</span></label>
    </fieldset>
    <ul className="pricing-grid">{plans.map(plan => <li key={plan.name} className={plan.name === 'Researcher' ? 'pricing-highlight' : undefined}>
      <h3>{plan.name}</h3>
      <p className="pricing-price"><strong>{plan.monthly && yearly ? `$${plan.monthly * 10}` : plan.price}</strong>{plan.monthly && <span>{yearly ? ' a year' : ' a month'}</span>}</p>
      <p className="pricing-yearly">{plan.monthly && (yearly ? `$${plan.monthly * 2} less than paying monthly` : `or $${plan.monthly * 10} a year`)}</p>
      <p className="pricing-people">{plan.people}</p>
      <ul>{plan.features.map(feature => typeof feature === 'string' ? <li key={feature}>{feature}</li> : <li key={feature.soon}>{feature.soon} <em>Coming soon</em></li>)}</ul>
      <a className={`pill ${plan.name === 'Researcher' ? 'primary' : 'demo-button'}`} href={plan.monthly ? `${plan.href}&period=${yearly ? 'year' : 'month'}` : plan.href ?? cta}>{plan.action}</a>
    </li>)}</ul>
    <p className="pricing-note">Agents run on your own agent CLI plans, such as Claude Code or Codex, billed by their providers.<br/>One price per workspace, excluding tax. Prices in the App Store can differ. You can also self-host Lykeion under AGPL-3.0.</p>
  </section>;
}
