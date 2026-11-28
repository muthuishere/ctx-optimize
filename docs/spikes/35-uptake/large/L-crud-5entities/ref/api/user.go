package api

// User is the user entity.
type User struct {
	ID     string  `json:"id"`
	Email  string  `json:"email"`
	Name   string  `json:"name"`
	Age    *int    `json:"age,omitempty"`
	Role   string  `json:"role"`
	Active *bool   `json:"active,omitempty"`
	Bio    *string `json:"bio,omitempty"`
}

// decodeUser reads the entity from a decoded JSON object, reporting missing and mistyped fields.
func decodeUser(m map[string]any) (User, []FieldError) {
	var u User
	var errs []FieldError
	u.Email, _ = getString(m, "email", true, &errs)
	u.Name, _ = getString(m, "name", true, &errs)
	if v, ok := getInt(m, "age", false, &errs); ok {
		u.Age = &v
	}
	u.Role, _ = getString(m, "role", true, &errs)
	if v, ok := getBool(m, "active", false, &errs); ok {
		u.Active = &v
	}
	if v, ok := getString(m, "bio", false, &errs); ok {
		u.Bio = &v
	}
	return u, errs
}

// Validate checks ranges and enums of a decoded User.
func (u User) Validate() []FieldError {
	var errs []FieldError
	checkRange(&errs, "email", len([]rune(u.Email)), 3, 60, "length")
	checkRange(&errs, "name", len([]rune(u.Name)), 1, 40, "length")
	if u.Age != nil {
		checkRange(&errs, "age", (*u.Age), 13, 120, "value")
	}
	checkEnum(&errs, "role", u.Role, []string{"admin", "member", "guest"})
	if u.Active != nil {
		_ = (*u.Active)
	}
	if u.Bio != nil {
		checkRange(&errs, "bio", len([]rune((*u.Bio))), noBound, 200, "length")
	}
	return errs
}
