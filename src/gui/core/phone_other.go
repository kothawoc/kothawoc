//go:build !android

package main

import "personalsync/phone"

func phoneData() phone.System { return nil }
