import type { Metadata } from 'next';
import Link from 'next/link';
import { pageMetadata } from '../../seo';

export const metadata: Metadata = pageMetadata({ title: 'Privacy Policy · Lykeion', description: 'The Lykeion Privacy Policy.', path: '/privacy/' });

export default function PrivacyPage() {
  return (
    <main className="legal-page">
      <div className="legal-content">
        <Link className="home" href="/">
          {'Lykeion'}
        </Link>
        <h1>{'Privacy Policy'}</h1>
        <p className="updated">{'Last updated: 30 December 2026'}</p>
        <h2>{'Who is responsible'}</h2>
        <p>
          {
            '\n        Lykeion (app.lykeion.tech and the Lykeion desktop app) is run by a private individual resident in\n        Denmark, who is the data controller under the EU General Data Protection Regulation (GDPR). For anything about\n        your data, write to '
          }
          <a href="mailto:privacy@lykeion.tech">{'privacy@lykeion.tech'}</a>
          {
            ". If you need the controller's full name and postal address, for example to exercise your rights, ask at\n        the same address.\n      "
          }
        </p>
        <h2>{'Our rule'}</h2>
        <p>
          {
            "\n        Your research runs on your computer, through your own agent accounts. Lykeion's server keeps your workspace\n        so your lab can share it, and never hands your content to an AI company unless you turn that on. The\n        phone notifications you turn on are the one other place where short pieces of it leave the server (see Expo\n        below).\n      "
          }
        </p>
        <h2>{'What we collect'}</h2>
        <ul>
          <li>
            <strong>{'Account:'}</strong>
            {
              ' your email address, the name you give, your time zone and, if you sign in with\n          Google, your Google account ID, name and email. If you use Apple sign-in in the iPhone app, your Apple account ID,\n          name and email (or the relay address Apple gives us). We never receive your Google or Apple password. If you save a\n          TypeSafe key, we store it encrypted and use it only to ask Jev about studies you own. If you save an\n          OpenRouter key, we store it encrypted and send it only to your own computers, for OpenCode to use.\n        '
            }
          </li>
          <li>
            <strong>{'Paid plans:'}</strong>
            {
              ' which plan a workspace has, its billing period and status, and the IDs Stripe gives the customer and the\n          subscription, or the transaction ID Apple gives the subscription. We never receive your full card number. If an owner turns on Jev for a workspace, we keep who\n          did it, when, and how many requests were sent each month.\n        '
            }
          </li>
          <li>
            <strong>{'Sign-in codes:'}</strong>
            {
              ' when you sign in by email we store a hashed one-time code, which expires within\n          minutes.\n        '
            }
          </li>
          <li>
            <strong>{'Your work:'}</strong>
            {
              ' the content you and your agents put in a workspace: studies, files, comments,\n          reports, records of agent runs, Autoresearch runs, Coresearch projects, conversations with Aristotle, the\n          agents, Teams and skills you set up, Decisions and Inbox items, connectors (their keys are stored\n          encrypted) and the email addresses of people you invite.\n        '
            }
          </li>
          <li>
            <strong>{'Connected machines:'}</strong>
            {
              ' when you connect a computer, its name, operating system and which agent\n          tools it can run, and for each run the usage your agent tool reports (tokens and cost).\n        '
            }
          </li>
          <li>
            <strong>{'Technical data:'}</strong>
            {
              ' your IP address, used to limit repeated sign-in attempts and kept in our\n          server logs, which rotate and are overwritten.\n        '
            }
          </li>
        </ul>
        <p>
          {
            'We do not use advertising, analytics or tracking tools, and we do not sell or share your data for marketing.'
          }
        </p>
        <h2>{'Cookies'}</h2>
        <p>
          {
            '\n        We set only cookies needed for the service: a sign-in cookie that keeps you signed in for up to 1 day on the website or 30 days in the desktop app, and a\n        short-lived cookie that protects Google sign-in. Apple sign-in exists only in the iPhone app and sets no cookie. Neither cookie is used for tracking, so no consent banner is needed.\n      '
          }
        </p>
        <h2>{'Why we use it, and on what legal basis'}</h2>
        <ul>
          <li>
            {
              'To provide Lykeion to you: running your account and workspaces, and the plans you buy, including\n              the IDs Stripe gives the customer and the subscription and the transaction ID Apple gives the\n              subscription (GDPR Art. 6(1)(b),\n              contract).'
            }
          </li>
          <li>
            {
              '\n          To keep the service secure and recoverable: rate limiting, logs and encrypted backups (Art. 6(1)(f),\n          legitimate interest).\n        '
            }
          </li>
          <li>{'To send you sign-in codes and service emails (Art. 6(1)(b)).'}</li>
        </ul>
        <h2>{'Who processes it for us'}</h2>
        <ul>
          <li>
            <strong>{'Hostinger International Ltd.'}</strong>
            {' hosts the server and sends our emails.'}
          </li>
          <li>
            <strong>{'Cloudflare, Inc.'}</strong>
            {
              ' stores our nightly backups in its EU region. Backups are encrypted before\n          they leave our server, with a key only we hold.\n        '
            }
          </li>
          <li>
            <strong>{'Google LLC'}</strong>
            {
              " handles Google sign-in, only if you choose it, under Google's own privacy policy.\n        "
            }
          </li>
          <li>
            <strong>{'Apple'}</strong>
            {
              ' sells our plans in the iPhone app and handles the payment, tax and refunds, under its own privacy policy. With a purchase we send it the ID of your workspace, never your research. It also handles Apple sign-in in the iPhone app, only if you choose it.\n        '
            }
          </li>
          <li>
            <strong>{'650 Industries, Inc. (Expo)'}</strong>
            {
              ' delivers notifications to your phone through Apple Push Notification service or Google\'s Firebase Cloud Messaging, if you\n          turn them on. Expo, and Apple or Google after it, receive your phone\'s notification address and the notification\n          itself. Its text can include research content: the title of a study, the first line of a decision or Inbox item\n          waiting for you, or the title of an Autoresearch project and the first line of its report. It also carries the\n          IDs of the workspace and item it links to.\n        '
            }
          </li>
          <li>
            <strong>{'Stripe'}</strong>
            {
              ', including Stripe Technology Europe, Limited, sells our paid plans and handles the payment, tax, receipts\n          and payment support, also under the name Link. You give it your payment and billing details directly, under\n          its own privacy policy. We send it the ID of your workspace and the plan you chose, never your research.\n        '
            }
          </li>
          <li>
            <strong>{'TypeSafe AI, Inc.'}</strong>
            {
              ' runs Jev, the AI model that reviews a study before it moves to the next stage, only for studies whose\n          owner has saved their own TypeSafe key, or in Lab and Enterprise workspaces where an owner turned on Jev\n          under our key. It then receives the study content under review, including attached\n          images, but not your account details. It processes them in the United States and does not use them to train\n          its models. Otherwise nothing is sent to TypeSafe and the owner approves each stage.\n        '
            }
          </li>
        </ul>
        <p>
          {
            '\n        When your agents look up scientific literature, Lykeion sends their search queries, without your account\n        details, to public databases such as OpenAlex, Europe PMC and arXiv.\n      '
          }
        </p>
        <p>
          {
            '\n        Agents run on your own computer, using agent tools (for example Claude Code or Codex) signed in with your own\n        accounts. What those tools send to their providers is governed by your agreement with those providers, not by\n        this policy.\n      '
          }
        </p>
        <h2>{'Transfers outside the EU/EEA'}</h2>
        <p>
          {
            '\n        Some of the companies above are in the United States or may process data there: Google LLC, Apple Inc., 650\n        Industries, Inc. (Expo), TypeSafe AI, Inc., and Stripe\'s and Cloudflare\'s US companies. For these transfers we rely on\n        the EU–US Data Privacy Framework where the recipient is certified, and otherwise on the European Commission\'s\n        Standard Contractual Clauses. Ask us at the address above for a copy of the safeguards.\n      '
          }
        </p>
        <h2>{'How long we keep it'}</h2>
        <p>
          {
            '\n        We keep your account and workspace content while your account exists. When you delete content, it is removed\n        from the live service within 30 days. You can delete your account in the iPhone app (Profile, then Delete\n        account) or by asking us: your name, email, sign-ins, devices and keys are erased, and labs where you were the\n        only member are deleted with their work. What you added to labs other people still use stays there, credited to\n        \"Deleted user\", because it is part of their work; if you were a lab\'s only owner, its longest-standing member\n        becomes owner. Deleted data disappears from backups when they expire, which happens within a further 30 days. A workspace\'s plan record (its plan, billing period, status and\n        the Stripe or Apple IDs), whether the plan was bought through Stripe or through Apple, is kept while the workspace\n        exists and deleted with it on the same schedule. Receipts, invoices and payment records are held by Stripe or Apple\n        under their own policies. Server logs rotate and are overwritten automatically.\n      '
          }
        </p>
        <h2>{'Your rights'}</h2>
        <p>
          {
            '\n        You can ask to access, correct, delete or export your data, to restrict or object to its use, by writing to\n        '
          }
          <a href="mailto:privacy@lykeion.tech">{'privacy@lykeion.tech'}</a>
          {
            '. We answer within one month. You can also\n        complain to the Danish data protection authority,\n        '
          }
          <a href="https://www.datatilsynet.dk">{'Datatilsynet'}</a>
          {', or to the authority where you live.\n      '}
        </p>
        <h2>{'Age'}</h2>
        <p>{'Lykeion is not for people under 16. We do not knowingly collect data from them.'}</p>
        <h2>{'Changes'}</h2>
        <p>
          {
            '\n        If we change this policy, we update the date above and, for significant changes, tell signed-in users by email\n        before the change applies.\n      '
          }
        </p>
        <p className="foot">
          <a href="/terms/">{'Terms of Service'}</a>
        </p>
      </div>
    </main>
  );
}
