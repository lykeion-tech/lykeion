'use client';

import { useEffect, useState } from 'react';
import { loadSession } from '../../bridge';
import GetStarted from '../get-started';
import SiteFooter from '../site-footer';
import SiteHeader from '../site-header';

export default function CompareShell({ children }: { children: React.ReactNode }) {
  const [cta, setCta] = useState('/app/#/signin');
  useEffect(() => { void loadSession().then(({ user, destination }) => { if (user) setCta(destination ?? '/app/'); }).catch(() => {}); }, []);
  return <><SiteHeader cta={cta}/><main>{children}<div className="comparison-cta"><GetStarted cta={cta} showDemo={false}/></div></main><SiteFooter/></>;
}
