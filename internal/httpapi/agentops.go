package httpapi

// AgentMode says how an agent that a user authorized over MCP gets at an
// operation of the REST API.
type AgentMode int

const (
	// AgentNone: not meant for agents and not mentioned to them, such as the
	// steps of logging in.
	AgentNone AgentMode = iota
	// AgentConsole: the user does this in the Web console themselves; agents
	// are told why (AgentOperation.Why).
	AgentConsole
	// AgentRead: the agent calls it; it changes nothing.
	AgentRead
	// AgentChange: the agent calls it; the authorization must allow writing.
	AgentChange
	// AgentConfirm: the agent prepares the call, and the user looks at it in
	// the Web console and runs it with their own login, or refuses. For what
	// cannot be undone, what decides who gets at secrets or where they are
	// sent, and what takes or returns a secret.
	AgentConfirm
)

// AgentScope is what an authorization must include for an operation.
type AgentScope int

const (
	// AgentProjects: the project the operation is about.
	AgentProjects AgentScope = iota
	// AgentAllProjects: every project of the organization.
	AgentAllProjects
	// AgentOrg: managing the organization and the instance.
	AgentOrg
)

// AgentOperation is how agents use one operation. Secrets, Hides, Shows and
// IDs are paths into JSON: names separated by dots, [] for each element.
type AgentOperation struct {
	Mode  AgentMode
	Scope AgentScope
	// Secrets are fields of the request body only the user may fill in, on
	// the page that confirms the call. Needs AgentConfirm.
	Secrets []string
	// Hides are fields of the response that hold a secret: the user sees
	// them on the page, the agent never. Needs AgentConfirm.
	Hides []string
	// Shows are further fields of the response the user needs with Hides.
	Shows []string
	// IDs are parameters and fields of the body that hold an id nobody can
	// read; the value is the operation that lists what they stand for.
	IDs map[string]string
	// WholeProject: needs every environment of the project.
	WholeProject bool
	// Tool: another MCP tool calls the operation; agents do not pick it from
	// the list of actions.
	Tool bool
	// Why tells agents the reason for AgentConsole.
	Why string
}

const (
	whyValue   = "it returns values of keys, which agents never receive; the user can look at them in the EnvArk console"
	whyAccount = "it concerns the user's own account and how they log in; they change it in the EnvArk console under personal settings"
	whyRootKey = "it hands out or replaces the root key of the instance, which the user has to keep safe themselves, in the EnvArk console under instance settings"
	whyGitHub  = "it goes through a page of GitHub where the user logs in; they start it in the EnvArk console, under instance settings for the GitHub App and under sync targets for repositories"
	whyExport  = "it is a file download of the console; the list operation of the same log returns the same events"
)

// AgentSubjects in AgentOperation.IDs: a user, user group or machine identity.
const AgentSubjects = "subjects"

func agentOps(op AgentOperation, ids ...string) map[string]AgentOperation {
	out := map[string]AgentOperation{}
	for _, id := range ids {
		out[id] = op
	}
	return out
}

// AgentOperations says for every operation of the REST API how agents use
// it; a test fails when one is missing. What an agent calls itself
// (AgentRead, AgentChange) must neither take nor return the value of a key, a
// private key or any other secret: adding one here opens it to every agent a
// user authorized.
var AgentOperations = merge(
	// Reading. Lists that span projects leave out those the authorization
	// does not include.
	agentOps(AgentOperation{Mode: AgentRead},
		"listProjects", "getProject", "getEnvironment", "compareEnvironments", "getEnvironmentHistory", "previewEnvironmentRollback",
		"getSecret", "search", "listCertificates", "getCertificate", "listCertTemplates", "listApprovalRequests", "getApprovalRequest",
		"listKMSKeys", "getKMSKey", "kmsVerify", "listDatabases", "getDatabase", "listCredentials", "listRotations",
		"listCACertificates", "getCACertificate"),
	agentOps(AgentOperation{Mode: AgentRead, Scope: AgentOrg},
		"getOrgAccess", "getOrgSettings", "listMembers", "getMember", "listInvitations", "listGroups", "getGroup", "listRoles", "getRole",
		"listPolicies", "previewScope", "listMachineIdentities", "getAppRole", "getTrustRule", "getApprovalProtection", "getApprovalSummary",
		"listAuditEvents", "listCAs", "getCA", "listSyncTargets", "getSyncTarget", "listGateways",
		"getBackup", "listBackupSnapshots", "getBackupStatus", "listInstanceAdmins", "listInstanceAuditEvents", "listIdentityProviders",
		"getInstanceLimits", "getLoginSettings", "getMailSettings", "getMCPSettings", "getRegistrationSettings", "getRootKey",
		"getGitHubApp", "listGitHubRepositories"),

	// Changes that can be undone and let nobody at anything new.
	agentOps(AgentOperation{Mode: AgentChange},
		"updateProject", "createEnvironment", "createFolder", "createKMSKey", "kmsSign", "kmsEncrypt", "updateRotation", "runRotation", "withdrawRequest"),
	agentOps(AgentOperation{Mode: AgentChange, Scope: AgentAllProjects}, "createProject"),
	agentOps(AgentOperation{Mode: AgentChange, Scope: AgentOrg}, "createGroup", "updateGroup", "runSyncTarget", "startBackup"),
	map[string]AgentOperation{"applyChanges": {Mode: AgentChange, Tool: true}},

	// Within projects, confirmed by the user.
	agentOps(AgentOperation{Mode: AgentConfirm},
		"deleteEnvironment", "deleteFolder", "rollbackEnvironment", "deleteCertificate", "deleteCertTemplate", "updateCertTemplate",
		"deleteDatabase", "createRotation", "deleteKMSKey"),
	map[string]AgentOperation{
		"deleteProject":            {Mode: AgentConfirm, WholeProject: true},
		"rollbackSecret":           {Mode: AgentConfirm, IDs: map[string]string{"secret": "getSecret"}},
		"shareSecret":              {Mode: AgentConfirm, IDs: map[string]string{"secret": "getSecret"}, Hides: []string{"token"}},
		"kmsDecrypt":               {Mode: AgentConfirm, Hides: []string{"plaintext"}},
		"createCertificate":        {Mode: AgentConfirm, Secrets: []string{"file", "password", "key_file", "key_password"}},
		"createCertificateVersion": {Mode: AgentConfirm, Secrets: []string{"file", "password", "key_file", "key_password"}},
		"exportCertificate":        {Mode: AgentConfirm, Secrets: []string{"password"}, Hides: []string{"content"}},
		"issueCertificate":         {Mode: AgentConfirm, Hides: []string{"private_key"}, Shows: []string{"certificate", "chain"}},
		"createDatabase":           {Mode: AgentConfirm, Secrets: []string{"password"}},
		"testDatabase":             {Mode: AgentConfirm, Secrets: []string{"password"}},
		"updateDatabase":           {Mode: AgentConfirm, Secrets: []string{"password"}},
		"createCredential":         {Mode: AgentConfirm, Hides: []string{"password"}, Shows: []string{"host", "port", "dbname", "username"}},
		"revokeCredential":         {Mode: AgentConfirm, IDs: map[string]string{"id": "listCredentials"}},
		"deleteRotation":           {Mode: AgentConfirm, IDs: map[string]string{"id": "listRotations"}},
	},

	// The organization, confirmed by the user.
	agentOps(AgentOperation{Mode: AgentConfirm, Scope: AgentOrg},
		"createOrg", "approveRequest", "rejectRequest", "setEnvironmentProtection", "setKMSKeyProtection",
		"disableMember", "enableMember", "changeMemberEmail", "createRole", "createCA", "deleteCA", "revokeCA", "revokeIssuedCertificate",
		"createCertTemplate", "deleteGateway", "createTrustRule"),
	map[string]AgentOperation{
		"createMember":               {Mode: AgentConfirm, Scope: AgentOrg, Secrets: []string{"password"}, IDs: map[string]string{"roles[]": "listRoles", "groups[]": "listGroups"}},
		"resetMemberPassword":        {Mode: AgentConfirm, Scope: AgentOrg, Secrets: []string{"password"}},
		"createInvitation":           {Mode: AgentConfirm, Scope: AgentOrg, Hides: []string{"token"}, IDs: map[string]string{"roles[]": "listRoles", "groups[]": "listGroups"}},
		"resendInvitation":           {Mode: AgentConfirm, Scope: AgentOrg, Hides: []string{"token"}, IDs: map[string]string{"invitation": "listInvitations"}},
		"withdrawInvitation":         {Mode: AgentConfirm, Scope: AgentOrg, IDs: map[string]string{"invitation": "listInvitations"}},
		"deleteGroup":                {Mode: AgentConfirm, Scope: AgentOrg, IDs: map[string]string{"group": "listGroups"}},
		"addGroupMember":             {Mode: AgentConfirm, Scope: AgentOrg, IDs: map[string]string{"group": "listGroups"}},
		"removeGroupMember":          {Mode: AgentConfirm, Scope: AgentOrg, IDs: map[string]string{"group": "listGroups"}},
		"updateRole":                 {Mode: AgentConfirm, Scope: AgentOrg, IDs: map[string]string{"role": "listRoles"}},
		"deleteRole":                 {Mode: AgentConfirm, Scope: AgentOrg, IDs: map[string]string{"role": "listRoles"}},
		"grantRole":                  {Mode: AgentConfirm, Scope: AgentOrg, IDs: map[string]string{"role": "listRoles", "subject_id": AgentSubjects}},
		"revokeRole":                 {Mode: AgentConfirm, Scope: AgentOrg, IDs: map[string]string{"binding": "listRoles"}},
		"createPolicy":               {Mode: AgentConfirm, Scope: AgentOrg, IDs: map[string]string{"subject_id": AgentSubjects}},
		"deletePolicy":               {Mode: AgentConfirm, Scope: AgentOrg, IDs: map[string]string{"policy": "listPolicies"}},
		"createAppRole":              {Mode: AgentConfirm, Scope: AgentOrg, Hides: []string{"secret"}, Shows: []string{"approle.client_id"}},
		"regenerateAppRoleSecret":    {Mode: AgentConfirm, Scope: AgentOrg, Hides: []string{"secret"}, Shows: []string{"approle.client_id"}, IDs: map[string]string{"approle": "listMachineIdentities"}},
		"updateAppRole":              {Mode: AgentConfirm, Scope: AgentOrg, IDs: map[string]string{"approle": "listMachineIdentities"}},
		"deleteAppRole":              {Mode: AgentConfirm, Scope: AgentOrg, IDs: map[string]string{"approle": "listMachineIdentities"}},
		"updateTrustRule":            {Mode: AgentConfirm, Scope: AgentOrg, IDs: map[string]string{"rule": "listMachineIdentities"}},
		"deleteTrustRule":            {Mode: AgentConfirm, Scope: AgentOrg, IDs: map[string]string{"rule": "listMachineIdentities"}},
		"updateOrgSettings":          {Mode: AgentConfirm, Scope: AgentOrg, Secrets: []string{"expiry_webhooks[].secret"}},
		"testExpiryWebhook":          {Mode: AgentConfirm, Scope: AgentOrg, Secrets: []string{"secret"}, IDs: map[string]string{"id": "getOrgSettings"}},
		"createSyncTarget":           {Mode: AgentConfirm, Scope: AgentOrg, Secrets: []string{"credential"}},
		"testSyncTarget":             {Mode: AgentConfirm, Scope: AgentOrg, Secrets: []string{"credential"}, IDs: map[string]string{"id": "listSyncTargets"}},
		"updateSyncTarget":           {Mode: AgentConfirm, Scope: AgentOrg, Secrets: []string{"credential"}, IDs: map[string]string{"id": "listSyncTargets"}},
		"deleteSyncTarget":           {Mode: AgentConfirm, Scope: AgentOrg, IDs: map[string]string{"id": "listSyncTargets"}},
		"disconnectGitHubRepository": {Mode: AgentConfirm, Scope: AgentOrg, IDs: map[string]string{"repository": "listGitHubRepositories"}},
		"createGateway":              {Mode: AgentConfirm, Scope: AgentOrg, Hides: []string{"token"}, Shows: []string{"server"}},
		"reregisterGateway":          {Mode: AgentConfirm, Scope: AgentOrg, Hides: []string{"token"}, Shows: []string{"server"}},
	},

	// The instance, confirmed by the user.
	agentOps(AgentOperation{Mode: AgentConfirm, Scope: AgentOrg},
		"grantInstanceAdmin", "revokeInstanceAdmin", "updateInstanceLimits", "updateLoginSettings", "deleteMailSettings", "updateMCPSettings",
		"updateRegistrationSettings", "setBackupPublicKey", "clearBackupPublicKey", "setBackupRetention", "deleteGitHubApp"),
	map[string]AgentOperation{
		"createIdentityProvider": {Mode: AgentConfirm, Scope: AgentOrg, Secrets: []string{"client_secret"}},
		"updateIdentityProvider": {Mode: AgentConfirm, Scope: AgentOrg, Secrets: []string{"client_secret"}, IDs: map[string]string{"id": "listIdentityProviders"}},
		"deleteIdentityProvider": {Mode: AgentConfirm, Scope: AgentOrg, IDs: map[string]string{"id": "listIdentityProviders"}},
		"updateMailSettings":     {Mode: AgentConfirm, Scope: AgentOrg, Secrets: []string{"password"}},
		"testMailSettings":       {Mode: AgentConfirm, Scope: AgentOrg, Secrets: []string{"password"}},
		"createBackupTarget":     {Mode: AgentConfirm, Scope: AgentOrg, Secrets: []string{"secret"}},
		"testBackupTarget":       {Mode: AgentConfirm, Scope: AgentOrg, Secrets: []string{"secret"}, IDs: map[string]string{"id": "getBackup"}},
		"updateBackupTarget":     {Mode: AgentConfirm, Scope: AgentOrg, Secrets: []string{"secret"}, IDs: map[string]string{"target": "getBackup"}},
		"deleteBackupTarget":     {Mode: AgentConfirm, Scope: AgentOrg, IDs: map[string]string{"target": "getBackup"}},
	},

	// Left to the user.
	agentOps(AgentOperation{Mode: AgentConsole, Why: whyValue}, "readEnvironmentValues", "revealSecret", "readApprovalValues"),
	agentOps(AgentOperation{Mode: AgentConsole, Why: whyExport}, "exportAuditEvents", "exportInstanceAuditEvents"),
	agentOps(AgentOperation{Mode: AgentConsole, Why: whyGitHub}, "startGitHubAppRegistration", "startGitHubAuthorization"),
	agentOps(AgentOperation{Mode: AgentConsole, Why: whyRootKey}, "prepareRootKeyRotation", "confirmRootKeyRotation", "prepareCustodySwitch", "confirmCustodySwitch"),
	agentOps(AgentOperation{Mode: AgentConsole, Why: whyAccount},
		"getMe", "setLanguage", "startEmailChange", "confirmEmailChange", "removeEmail", "changePassword", "removePassword", "startTOTP", "confirmTOTP", "disableTOTP",
		"listPasskeys", "startPasskeyRegistration", "createPasskey", "deletePasskey", "startIdentityBinding", "unbindIdentity",
		"listCliLogins", "revokeCliLogin", "listAgents", "updateAgent", "revokeAgent", "listMyInvitations", "acceptInvitation", "declineInvitation"),

	// Steps of other programs and of the console's own pages.
	agentOps(AgentOperation{},
		"getMeta", "getCRL", "streamChanges", "inspectCertificate", "registerGateway", "openShare",
		"login", "logout", "loginTOTP", "loginPasskey", "startPasskeyLogin", "loginPasskeyOnly", "startPasskeyOnlyLogin", "sendLoginLink", "loginEmailLink",
		"listLoginProviders", "startSSOLogin", "finishSSOLogin", "startSSOReauth", "reauth", "startPasskeyReauth",
		"startRegistration", "checkRegistration", "completeRegistration", "openInvitation", "joinByInvitation", "registerByInvitation", "declineByLink",
		"startCliLogin", "getCliLoginRequest", "allowCliLogin", "denyCliLogin", "cliLoginToken", "cliLogout", "cliWhoami",
		"machineLoginAppRole", "machineLoginOIDC", "machineRenewToken", "machineRevokeToken", "machineGetToken",
		"completeSetup", "createRecoveryKit", "getRestore", "startRestore", "getUnsealStatus", "unseal", "unsealLogin", "resetUnseal",
		"getAgentAuthorization", "allowAgent", "denyAgent", "getAgentInput", "fillAgentInput", "declineAgentInput",
		"getAgentAction", "confirmAgentAction", "declineAgentAction",
		"finishGitHubAppRegistration", "finishGitHubAuthorization", "connectGitHubRepositories"),
)

func merge(parts ...map[string]AgentOperation) map[string]AgentOperation {
	out := map[string]AgentOperation{}
	for _, part := range parts {
		for id, op := range part {
			if _, ok := out[id]; ok {
				panic("httpapi: AgentOperations names " + id + " twice")
			}
			out[id] = op
		}
	}
	return out
}
