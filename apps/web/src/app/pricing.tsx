// Prices are flat per workspace, in US dollars, excluding tax.
// `soon` marks what isn't live yet: remove it only when people can use that line.
type Feature = string | { soon: string };

export const plans: { name: string; price: string; yearly?: string; people: string; features: Feature[]; action: string; href?: string }[] = [
  { name: 'Researcher', price: 'Free', people: 'For one person', features: ['Full studies, all four stages', 'Autoresearch and Coresearch', 'Slack and GitHub', 'Jev with your own key'], action: 'Get started' },
  { name: 'Group', price: '$39', yearly: '$390 a year', people: 'Up to 5 people', features: ['Everything in Researcher', 'One shared workspace', { soon: 'Phone app' }], action: 'Get Group', href: '/contact-sales/?plan=group' },
  { name: 'Lab', price: '$79', yearly: '$790 a year', people: 'Up to 10 people', features: ['Everything in Group', { soon: 'Jev included, no key needed' }, 'Priority support'], action: 'Get Lab', href: '/contact-sales/?plan=lab' },
  { name: 'Enterprise', price: 'Custom', people: 'More than 10 people', features: ['Everything in Lab', { soon: 'Phone app for your own server' }, 'Commercial licence', 'Setup help'], action: 'Contact sales', href: '/contact-sales/' },
];

export default function Pricing({ cta }: { cta: string }) {
  return <section className="pricing wrap" id="pricing">
    <div className="center-title"><h2>Start free. Pay when your lab grows.</h2></div>
    <ul className="pricing-grid">{plans.map(plan => <li key={plan.name} className={plan.name === 'Enterprise' ? 'pricing-highlight' : undefined}>
      <h3>{plan.name}</h3>
      <p className="pricing-price"><strong>{plan.price}</strong>{plan.yearly && <span> a month</span>}</p>
      <p className="pricing-yearly">{plan.yearly && `or ${plan.yearly}`}</p>
      <p className="pricing-people">{plan.people}</p>
      <ul>{plan.features.map(feature => typeof feature === 'string' ? <li key={feature}>{feature}</li> : <li key={feature.soon}>{feature.soon} <em>Coming soon</em></li>)}</ul>
      <a className={`pill ${plan.name === 'Researcher' ? 'primary' : 'demo-button'}`} href={plan.href ?? cta}>{plan.action}</a>
    </li>)}</ul>
    <p className="pricing-note">Agents run on your own agent CLI plans, such as Claude Code or Codex, billed by their providers.<br/>One price per workspace, excluding tax. You can also self-host Lykeion under AGPL-3.0.</p>
  </section>;
}
