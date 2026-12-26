# A new GitLab gives no API token for the password of `root`

- **Rules:** GITLAB-23, GITLAB-24, GITLAB-26, GITLAB-27
- **Source:** documents of GitLab 19 and the code on main-v3. **Nothing of it ever ran on a
  real GitLab.**
- **Code on main-v3:** `addons/gitlab/driver/bootstrap.rb`

- GitLab 19.0 removed the login with user and password for OAuth
  (`grant_type=password`). So no request gives a first token.
- The way of the vendor is `gitlab-rails runner` in the Toolbox pod (`app=toolbox`),
  with `oc exec -i`. Ruby needs a minute or more to start.
- Give values on standard input. An argument is in the process list, and a value in the
  script is in the log of the API server.
- An end of `oc exec` does not end the script in the pod. Look at the next start whether
  the token is there.
- **GitLab shows the value of a token once.** After a lost answer, revoke that token and
  make a new one.
- A personal token has an end, at most 365 days by default. A deploy token can have
  none.
- A deploy token reads one project. Its user name can be chosen.
- The Secret of the first password counts only at the first start. A later change of the
  Secret changes nothing.
- `Running` of the `GitLab` object proves neither a login nor a push. Try both.
