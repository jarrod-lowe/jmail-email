# jmail-email

The email part of jmail, a personal messaging service. It takes in what
[`ses-mail`](https://github.com/jarrod-lowe/ses-mail) receives, reads each email, and gives it to
[`jmail-core`](https://github.com/jarrod-lowe/jmail-core), which keeps it. Later it will send email too.

The parser for an email's headers is the Go package [`internal/header`](internal/header/header.go).
Its text, a shorter text without quotes and signatures, the preview, HTML that is safe to show, and its attachments
and pictures as files come from
[`internal/body`](internal/body/body.go), which uses the libraries [enmime](https://github.com/jhillyerd/enmime) to take
the email apart, [mimetype](https://github.com/gabriel-vasile/mimetype) to tell what a file is if the sender didn't say,
[bluemonday](https://github.com/microcosm-cc/bluemonday) to pick what may stay of its HTML, and
[tdewolff/parse](https://github.com/tdewolff/parse), [go-premailer](https://github.com/vanng822/go-premailer) and
[csscolorparser](https://github.com/mazznoer/csscolorparser) to read the styles in it and leave out text that nobody
would see. What is safe of its style sheets stays, in an `@scope`, so that it fits a phone and dark mode but can't touch the
page that shows it. No library was good enough at finding quotes, so those rules are ours.
What SES's own checks say about its sender, spam and viruses comes from
[`internal/verdict`](internal/verdict/verdict.go).

`ses-mail` puts each email it receives, as a few fields and no content, on the queue `received`. The function
[`receive`](handlers/receive/received_queue.go) handles one at a time:

1. **It asks core who owns each address that the email was sent to:** the address itself, then without its `+tag`, then
   everything at its domain.
2. **It gets the raw email.** `ses-mail` gives it a [link that works for a few minutes](internal/rawemail/rawemail.go), as
   it may not read `ses-mail`'s storage. An email that `ses-mail` no longer has fails.
3. **It stores the email in core for each account that owns an address,** as [`internal/message`](internal/message/message.go)
   makes it: the subject, a preview, the people in it, whether SES trusts it, its text and safe HTML, and as files the raw
   email, its attachments and its pictures. The sender also has `domains`: the domain of the address, and each one above it
   that has the same owner, as the [Public Suffix List](https://publicsuffix.org) that is built into
   [publicsuffix](https://pkg.go.dev/golang.org/x/net/publicsuffix) says. What only emails have is in `detail`, as [its
   schema](internal/message/schemas/email-1.json) says. [`threading.go`](internal/message/threading.go) makes the keys that
   core finds its thread by, from the IDs of the emails that it follows and from its subject. **An email that can't be parsed
   is stored too,** with whatever could be read.
4. **If nobody owns some of the addresses,** the email goes to a second queue, `unrouted`, for those alone. `receive` looks
   them up again there on each try, in case somebody has claimed one since, and stores the email for them.

**A very long email is marked as cut.** Core takes 1 MB for all that it shows. If the texts and the HTML are more than that,
[`content.go`](internal/message/content.go) puts the HTML in a file, `html`. If the texts alone are still too long, it cuts
them and puts the whole text in a file, `text`.

**What sort of sender it is, is a guess.** [`sender.go`](internal/message/sender.go) makes it from the headers alone, which a
stranger wrote, and takes the first of these that fits:

- `bulk`: the email has a `List-Unsubscribe` or `List-Id`, or its `Precedence` is `bulk` or `list`.
- `organisation`: the part of the From address before the @ is that of a role, or has one as a word, as in `orders-nz@`.
- `person`: the address is at a provider of personal mailboxes, such as `gmail.com`.
- `unknown`: anything else, such as somebody at work, or an email that doesn't have exactly one From address.

The lists of roles and providers are short and ours, as those of the libraries take some companies for people. The
email is `automatic` if its `Auto-Submitted` header says that a program sent it. An email that is `bulk` is automatic only if
it is an automatic reply, and an automatic reply isn't `bulk` for its `Precedence` alone, as Gmail's holiday replies have one.
Nothing here knows any single service, so it never says `notification`: that is for a rule in core.

**Rules in core can go by two things that only an email has:**

- `scan`: what SES's spam and virus checks found, which is `clean`, `spam`, `virus`, `unsure` if SES couldn't tell, or
  `unchecked` if a check didn't work.
- `list`: the ID of the mailing list, from `List-Id`, as it is written there. It is missing if it has over 500 characters.

[`manifest.json`](handlers/receive/manifest.json) lists them, with their names and what each means. Core drops one that isn't there.

**The same email is stored once,** however often it comes. [`dedupe.go`](internal/message/dedupe.go) decides what the same
email is.

When a new copy of `receive` starts, it registers with core what an email is, from
[`manifest.json`](handlers/receive/manifest.json). If that fails it is only logged, and core uses what it had.

A message that fails is tried five times in all, and is then set aside in a queue of its own. An alarm then goes to
Pushover, and so it does if a message waits 15 minutes or the function crashes.

After each deployment, [tests](deploy-tests/smoke/) check that this project may call core as the type `email`, and as no
other.
