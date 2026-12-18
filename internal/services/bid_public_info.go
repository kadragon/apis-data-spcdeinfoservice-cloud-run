package services

var BidPublicInfoSpec = ServiceSpec{
	MountPath: "/BidPublicInfoService",
	BaseURL:   "https://apis.data.go.kr/1230000/ad/BidPublicInfoService",
	AllowedPaths: []string{
		"/getBidPblancListInfoServc",
	},
}
