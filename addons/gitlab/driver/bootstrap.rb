# Run once in the qualified Toolbox. Only JSON data comes from the caller.
# Keep output private and never print an exception or a user record.
begin
  input = JSON.parse(STDIN.read)
  abort unless %w[19.6.1 19.6.1-ee].include?(Gitlab::VERSION)
  admin = User.find_by_username("root")
  abort unless admin&.admin? && admin.active?
  abort if User.find_by_username(input.fetch("Username"))
  abort if User.find_by_email(input.fetch("Email"))
  abort unless Organizations::Organization.count == 1

  result = Users::CreateService.new(admin,
    username: input.fetch("Username"), email: input.fetch("Email"),
    name: input.fetch("DisplayName"), organization_id: Organizations::Organization.first.id,
    admin: false, can_create_group: true, force_random_password: true,
    skip_confirmation: true).execute
  abort unless result.success?
  user = result.payload.fetch(:user)
  abort unless user.persisted? && user.active? && !user.admin? && !user.bot?
  abort unless user.username == input.fetch("Username") && user.email == input.fetch("Email")
  abort unless user.can_create_group

  token = user.personal_access_tokens.create!(
    scopes: ["api"], name: input.fetch("Marker"), expires_at: input.fetch("Expires"))
  STDOUT.write(JSON.generate(user_id: user.id, id: token.id, token: token.token))
rescue StandardError
  exit 1
end
