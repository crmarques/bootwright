"""What this extension makes in GitLab, as data. The calls and the runbook send the same."""

USER = "bootwright"
SCOPES = ["api", "write_repository"]
READER = "bootwright-read"
MAINTAINER = 40

# Fixed text (GITLAB-24): what it makes comes on standard input, and no error shows it.
SCRIPT = """
begin
  input = JSON.parse(STDIN.read)
  unless PersonalAccessToken.find_by_token(input.fetch("value"))
    user = User.find_by_username(input.fetch("user"))
    token = user.personal_access_tokens.build(
      name: input.fetch("name"), scopes: input.fetch("scopes"), expires_at: input.fetch("days").days.from_now)
    token.set_token(input.fetch("value"))
    token.save!
  end
rescue StandardError => error
  STDERR.puts("The script failed: " + error.class.name)
  exit 1
end
"""


def text(mark):
    return "Made by Bootwright: " + mark


def first_token(mark):
    """For the script, still without its value."""
    return {"user": "root", "name": "bootwright first token " + mark, "scopes": ["api", "admin_mode"], "days": 1}


def user(mark, host):
    return {"username": USER, "name": "Bootwright", "email": "%s@%s" % (USER, host), "note": text(mark), "admin": False,
            "can_create_group": True, "force_random_password": True, "skip_confirmation": True}


def group(mark, path):
    maintainers = [{"access_level": MAINTAINER}]
    return {"name": path, "path": path, "visibility": "private", "description": text(mark),
            "default_branch_protection_defaults": {
                "allowed_to_push": maintainers, "allowed_to_merge": maintainers, "allow_force_push": False}}


def project(mark, name, group_id):
    # No `default_branch`: the API takes it only together with a first commit (GITLAB-29).
    return {"name": name, "path": name, "namespace_id": group_id, "visibility": "private", "description": text(mark)}


def rule(branch):
    return {"name": branch, "push_access_level": MAINTAINER, "merge_access_level": MAINTAINER,
            "allow_force_push": False}


def read_login():
    return {"name": READER, "username": "git", "scopes": ["read_repository"]}
