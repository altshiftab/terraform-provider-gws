package provider

// Attribute names and descriptions that several resources and data sources share.
const (
	customerAttribute      = "customer"
	descriptionAttribute   = "description"
	emailAttribute         = "email"
	etagDescription        = "ETag of the resource."
	groupEmailDescription  = "The group's email address."
	groupKeyAttribute      = "group_key"
	groupKeyDescription    = "The group's email address or unique ID."
	gmailUserIdAttribute   = "user_id"
	gmailUserIdDescription = `The user's email address or the special value "me".`
	// filterSubjectAttribute is the Gmail filter criterion, not the provider's impersonated subject.
	filterSubjectAttribute              = "subject"
	includeInGlobalAddressListAttribute = "include_in_global_address_list"
	verificationStatusAttribute         = "verification_status"
	// queryAttribute is a Gmail filter's search query and a policy's CEL query alike.
	queryAttribute = "query"
)
