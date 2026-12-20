package procurement

func Roles() [][]string {
	return [][]string{
		{"requester", "case", "write"}, {"manager", "case", "write"},
		{"manager", "manager", "read"}, {"manager", "manager", "approve"},
		{"delegate", "manager", "read"}, {"delegate", "manager", "approve"},
		{"buyer", "buyer", "read"}, {"buyer", "buyer", "claim"}, {"buyer", "buyer", "approve"},
		{"manager", "manager", "return"}, {"manager", "manager", "reject"}, {"delegate", "manager", "return"}, {"delegate", "manager", "reject"}, {"buyer", "buyer", "return"}, {"buyer", "buyer", "reject"},
		{"vendor", "bid", "read"}, {"vendor", "artifact", "download"},
	}
}

func Assignment(name string) bool { return name == "managerOfRequester" || name == "procurementGroup" }

const Correlation = "poId"
