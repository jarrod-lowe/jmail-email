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
would see. No library was good enough at finding quotes, so those rules are ours.
What SES's own checks say about its sender, spam and viruses comes from
[`internal/verdict`](internal/verdict/verdict.go), which nothing uses yet.

`ses-mail` puts each email it receives, as a few fields and no content, on the queue `received`. The function
[`receive`](handlers/receive/received_queue.go) handles them. **It isn't built yet, so it always fails:** a message
is tried five times, and is then set aside in a second queue. An alarm
then goes to Pushover, and so it does if a message waits 15 minutes or the function crashes.
