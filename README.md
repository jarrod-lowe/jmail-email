# jmail-email

The email part of jmail, a personal messaging service. It takes in what
[`ses-mail`](https://github.com/jarrod-lowe/ses-mail) receives, reads each email, and gives it to
[`jmail-core`](https://github.com/jarrod-lowe/jmail-core), which keeps it. Later it will send email too.

The parser for an email's headers is the Go package [`internal/header`](internal/header/header.go).
Its text and the preview come from [`internal/body`](internal/body/body.go), which uses the library
[enmime](https://github.com/jhillyerd/enmime) to take the email apart.
What SES's own checks say about its sender, spam and viruses comes from
[`internal/verdict`](internal/verdict/verdict.go), which nothing uses yet.

`ses-mail` puts each email it receives, as a few fields and no content, on the queue `received`. The function
[`receive`](handlers/receive/received_queue.go) handles them. **It isn't built yet, so it always fails:** a message
is tried five times, and is then set aside in a second queue. There is no alarm on that queue yet.
