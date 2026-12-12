'use client';

import { useEffect, useState } from 'react';
import { loadSession } from '../../bridge';
import SiteFooter from '../site-footer';
import SiteHeader from '../site-header';

export default function PluginsShell({ children }: { children: React.ReactNode }) {
  const [cta, setCta] = useState('/app/#/signin');
  useEffect(() => { void loadSession().then(({ user, destination }) => { if (user) setCta(destination ?? '/app/'); }).catch(() => {}); }, []);
  return <><SiteHeader cta={cta}/><main className="plugins-main">{children}</main><SiteFooter/></>;
}
