import type { Metadata } from 'next';
import Link from 'next/link';
import { pageMetadata } from '../../seo';

export const metadata: Metadata = pageMetadata({ title: 'Terms of Service · Lykeion', description: 'The terms of service for using Lykeion.', path: '/terms/' });

export default function TermsPage() {
  return (
    <main className="legal-page">
      <div className="legal-content">
        <Link className="home" href="/">
          {'Lykeion'}
        </Link>
        <h1>{'Terms of Service'}</h1>
        <p className="updated">{'Last updated: 14 December 2026'}</p>
        <h2>{'1. Who we are'}</h2>
        <p>
          {
            '\n        Lykeion (app.lykeion.tech and the Lykeion desktop app) is provided by a private\n        individual resident in Denmark ("we"). Contact: '
          }
          <a href="mailto:privacy@lykeion.tech">{'privacy@lykeion.tech'}</a>
          {'. By\n        creating an account you accept these terms.\n      '}
        </p>
        <h2>{'2. The service'}</h2>
        <p>
          {
            '\n        Lykeion is a research platform where AI agents running on your own computer carry out scientific work that you\n        steer. Plans and prices are on our website. We may change, limit or stop features, and will tell you in advance of changes\n        that significantly affect you where we reasonably can.\n      '
          }
        </p>
        <h2>{'3. Paid plans'}</h2>
        <p>
          {
            '\n        Group and Lab cost a fixed price per workspace, per month or per year, shown before you pay. Prices are in US dollars and exclude tax, which is added at checkout where it applies. Enterprise plans are agreed with you separately.\n      '
          }
        </p>
        <p>
          {
            '\n        You can also buy Group and Lab in the iPhone app. Apple then sells the plan, charges your Apple Account at the price shown in the app, and handles payment, tax and refunds under its own terms. The plan renews until you cancel it in your Apple Account\'s subscriptions. We can\'t cancel it for you: deleting your workspace or account does not stop Apple\'s charges.\n      '
          }
        </p>
        <p>
          {
            '\n        Stripe sells the plans bought on our website and is the merchant of record: your payment, tax, receipts and payment questions are handled by Stripe, also under the name Link, under the terms shown at checkout. We provide Lykeion itself and support for it.\n      '
          }
        </p>
        <p>
          {
            '\n        A plan renews by itself for another month or year until an owner of the workspace cancels it: in Settings, under Plan, if it was bought on our website, or in their Apple Account if it was bought in the iPhone app. After you cancel, the plan stays until the end of the period you paid for and is not charged again. Deleting the workspace cancels a plan bought on our website at once. If a payment fails, the seller tries again; if it keeps failing, the plan ends.\n      '
          }
        </p>
        <p>
          {
            '\n        For a plan bought on our website, you can ask for a refund within 60 days of a payment, through Link support or by writing to us. Apart from that, we do not refund the rest of a period you cancel, unless the law requires it. If you are a consumer in the EU, you can withdraw from the purchase within 14 days.\n      '
          }
        </p>
        <p>
          {
            '\n        A plan sets how many people a workspace can have. If a workspace has more, we email its owners, and after 14 days it becomes read-only: you can read your work but not start or change any, until the workspace fits its plan again. We do not delete work because of this.\n      '
          }
        </p>
        <p>
          {
            '\n        We will tell you by email at least 30 days before a price change applies to a plan you already have. You can cancel before then.\n      '
          }
        </p>
        <h2>{'4. Your account'}</h2>
        <p>
          {
            '\n        You must be at least 16 years old. Keep your sign-in secure; you are responsible for what happens in your\n        account and in the workspaces you manage.\n      '
          }
        </p>
        <h2>{'5. Your content'}</h2>
        <p>
          {
            '\n        You keep all rights to what you and your agents put into Lykeion. You give us permission to store, process\n        and display it only as needed to run the service for you and the people you share workspaces with. You are\n        responsible for having the right to upload what you upload, including data about other people.\n      '
          }
        </p>
        <h2>{'6. Agents and third-party tools'}</h2>
        <p>
          {
            '\n        Agents run through agent tools you install and sign in to yourself (for example Claude Code or Codex). Your\n        use of those tools, and any costs they charge, fall under your agreements with their providers.\n      '
          }
        </p>
        <p>
          {
            '\n        AI agents make mistakes. Results, citations and analyses produced in Lykeion can be wrong or incomplete, and\n        you are responsible for checking them before relying on or publishing them.\n      '
          }
        </p>
        <h2>{'7. Acceptable use'}</h2>
        <p>
          {
            "\n        Do not use Lykeion to break the law, infringe others' rights, attack or overload the service or other systems,\n        get around its security or limits, or process data you are not allowed to process. We may suspend or close\n        accounts that do, and will tell you why unless the law or security prevents it.\n      "
          }
        </p>
        <h2>{'8. Ending'}</h2>
        <p>
          {
            "\n        You can stop using Lykeion at any time and ask us to delete your account. We may end the service with at least\n        30 days' notice, during which you can export your work.\n      "
          }
        </p>
        <h2>{'9. Liability'}</h2>
        <p>
          {
            '\n        Lykeion is provided "as is", without warranties that it will be uninterrupted or error-free.\n        To the extent the law allows, we are not liable for lost data, lost profits or indirect damage. Nothing in\n        these terms limits liability that cannot be limited by law, such as for intent or gross negligence, or rights\n        you have as a consumer that cannot be waived.\n      '
          }
        </p>
        <h2>{'10. Privacy'}</h2>
        <p>
          {'How we handle personal data is set out in our '}
          <a href="/privacy/">{'Privacy Policy'}</a>
          {'.'}
        </p>
        <h2>{'11. Changes to these terms'}</h2>
        <p>
          {
            '\n        We will tell signed-in users by email at least 15 days before significant changes apply. If you keep using\n        Lykeion after that, the new terms apply.\n      '
          }
        </p>
        <h2>{'12. Law'}</h2>
        <p>
          {
            '\n        These terms are governed by Danish law. If you are a consumer, you keep the protection of the mandatory laws of\n        the country where you live and may bring proceedings in the courts there.\n      '
          }
        </p>
        <p className="foot">
          <a href="/privacy/">{'Privacy Policy'}</a>
        </p>
      </div>
    </main>
  );
}
