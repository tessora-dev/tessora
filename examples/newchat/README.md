# NewChat task card example

Reuse the Principal and scoped signing pattern through a versioned adapter. The card carries a task reference and display summary. Open a short-lived action session and re-read the task. The server verifies the exact version and actor. Expose no internal dispatch subjects to chat clients.

- [NewChat principal](https://github.com/julianshen/newchat/blob/b88e484badb778582d31ff9f4641822a0eb7f80e/pkg/principal/scope.go) and [authentication](https://github.com/julianshen/newchat/blob/b88e484badb778582d31ff9f4641822a0eb7f80e/auth-service/handler.go) inform the exchange adapter. Verify deployed role templates before enabling it.
