import type { Metadata } from 'next';
import Link from 'next/link';
import { pageMetadata } from '../../seo';

export const metadata: Metadata = pageMetadata({ title: 'Support · Lykeion', description: 'Get help with Lykeion, your plan and your account.', path: '/support/' });

const email = 'privacy@lykeion.tech';

export default function SupportPage() {
  return (
    <main className="legal-page">
      <div className="legal-content">
        <Link className="home" href="/">
          {'Lykeion'}
        </Link>
        <h1>{'Support'}</h1>
        <h2>{'Contact us'}</h2>
        <p>
          {'Write to '}
          <a href={'mailto:' + email}>{email}</a>
          {' with your question. Tell us the email you sign in with and, for a problem in the iPhone app, what you tapped and what you saw.'}
        </p>
        <h2>{'Getting started'}</h2>
        <p>
          {'Lykeion runs your research on your own computer. Install the desktop app from '}
          <Link href="/download/">{'Download'}</Link>
          {', sign in, and connect the computer to your lab. The '}
          <Link href="/docs/">{'documentation'}</Link>
          {' covers labs, studies, Aristotle and the phone app.'}
        </p>
        <h2>{'Plans bought in the iPhone app'}</h2>
        <p>
          {"Apple bills these plans. To change or cancel one, open Settings on your iPhone, tap your name, then Subscriptions. For a refund, ask Apple at "}
          <a href="https://reportaproblem.apple.com">{'reportaproblem.apple.com'}</a>
          {'. Deleting your lab or your account does not stop Apple from charging you.'}
        </p>
        <h2>{'Plans bought on the website'}</h2>
        <p>{"An owner can change or cancel the plan in the lab's Settings, under Plan."}</p>
        <h2>{'Delete your account'}</h2>
        <p>
          {'In the iPhone app, open Profile and tap Delete account. You can also write to '}
          <a href={'mailto:' + email}>{email}</a>
          {'. The '}
          <Link href="/privacy/">{'Privacy Policy'}</Link>
          {' says what happens to your data.'}
        </p>
        <p className="foot">
          <a href="/terms/">{'Terms of Service'}</a>
        </p>
      </div>
    </main>
  );
}
