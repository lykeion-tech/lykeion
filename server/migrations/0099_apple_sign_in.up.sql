-- Sign in with Apple identifies a person by Apple's stable subject; the email
-- Apple shares may be a private relay address and arrives only once.
ALTER TABLE "user" ADD COLUMN apple_sub text UNIQUE;
