package validation

import (
	"errors"
	"testing"

	playgroundValidator "github.com/go-playground/validator/v10"
	. "github.com/onsi/gomega"
)

func TestRegisterValidations_ReturnsError(t *testing.T) {
	tt := []struct {
		name          string
		registrations []validationRegistration
		wantSubstring string
	}{
		{
			name: "empty tag",
			registrations: []validationRegistration{
				{tag: "", fn: customImageURIValidator},
			},
			wantSubstring: `registering "" validation`,
		},
		{
			name: "nil validation function after a valid registration",
			registrations: []validationRegistration{
				{tag: "validTag", fn: customImageURIValidator},
				{tag: "nilFunc", fn: nil},
			},
			wantSubstring: `registering "nilFunc" validation`,
		},
	}

	for _, tc := range tt {
		t.Run(tc.name, func(t *testing.T) {
			RegisterTestingT(t)

			err := registerValidations(playgroundValidator.New(), tc.registrations)

			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring(tc.wantSubstring))
		})
	}
}

func TestValidateStruct_ReturnsRegistrationError(t *testing.T) {
	RegisterTestingT(t)

	registrationErr := errors.New(`registering "imageURI" validation: boom`)
	val := &validate{validator: playgroundValidator.New(), err: registrationErr}

	err := val.ValidateStruct(basicMicroVM)

	Expect(err).To(MatchError(registrationErr))
}
