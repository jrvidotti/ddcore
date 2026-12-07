import { defineMailTemplate, _ } from "@ddcore/sdk";

/**
 * The code someone asked for to sign in (#180).
 *
 * `sensitive` for the same reason as the recovery link: `code` signs the
 * reader in until it is spent or expires. See `core/mail/reset.mail.ts`. A
 * site may mail it with its own template instead (`auth.emailCode.template`),
 * which must be sensitive too.
 */
const site = () => _(ddcore.siteName());

export default defineMailTemplate<{ code: string; minutes: number }>({
  name: "core.login_code",
  sensitive: true,
  // never the code: a sensitive message's subject is still stored
  subject: () => _("Your sign-in code for {0}", [site()]),
  body: (d, b) => [
    b.p(_("Use this code to sign in to {0}:", [site()])),
    b.h(d.code),
    b.p(_("It expires in {0} minutes and can only be used once. If you did not ask for it, ignore this message: nobody can sign in without it.", [String(d.minutes)])),
  ],
});
