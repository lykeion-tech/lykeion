'use client';

import { useSyncExternalStore } from 'react';
import ContactForm, { planNames } from './contact-form';

const noUpdates = () => () => {};
const search = () => window.location.search;

// Get Group and Get Lab on the pricing cards open this page as /contact-sales/?plan=group or ?plan=lab,
// with &period=year when yearly is picked. The query is read once, so link here with a plain <a>, not next/link.
export default function ContactSales() {
  const query = new URLSearchParams(useSyncExternalStore(noUpdates, search, () => ''));
  const plan = query.get('plan') ?? '';
  return <ContactForm plan={Object.hasOwn(planNames, plan) ? plan : undefined} period={query.get('period') === 'year' ? 'year' : 'month'}/>;
}
