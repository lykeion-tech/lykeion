'use client';

import { useSyncExternalStore } from 'react';
import ContactForm, { planNames } from './contact-form';

const noUpdates = () => () => {};
const planFromUrl = () => new URLSearchParams(window.location.search).get('plan') ?? '';

// Get Group and Get Lab on the pricing cards open this page as /contact-sales/?plan=group or ?plan=lab.
export default function ContactSales() {
  const plan = useSyncExternalStore(noUpdates, planFromUrl, () => '');
  return <ContactForm plan={Object.hasOwn(planNames, plan) ? plan : undefined}/>;
}
