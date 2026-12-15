package precheck

import (
	"context"
	"testing"
)

// TestModelReviewAllowed 验证未授权或未配置模型时不进入模型链路。
// 参数 t 为单元测试上下文。
// 返回值 无。
func TestModelReviewAllowed(t *testing.T) {
	for _, tc := range []struct{ text, images, enabled, wantText, wantImages bool }{
		{true, true, false, false, false}, {false, true, true, false, false}, {true, false, true, true, false}, {true, true, true, true, true},
	} {
		m := reviewerManifest{Attachments: []reviewerFile{{ID: "test"}}}
		m.authorize(&aiExecution{authorized: tc.text, targetImages: tc.images}, reviewerProfile{TextEnabled: tc.enabled, ImagesEnabled: true})
		if m.AuthorizeText != tc.wantText || m.AuthorizeImages != tc.wantImages {
			t.Errorf("授权范围异常 %v", tc)
		}
	}
}

// TestClaimReadsAuthorization 验证领取记录带出批次授权状态。
// 参数 t 为隔离 PostgreSQL 验证上下文。
// 返回值 无。
func TestClaimReadsAuthorization(t *testing.T) {
	pool := isolatedPool(t)
	ctx := context.Background()
	service := New(pool, func(context.Context, string) (Snapshot, error) {
		return Snapshot{Revision: 1}, nil
	})
	const plain = "00000000-0000-4000-8000-0000000000a1"
	const authorized = "00000000-0000-4000-8000-0000000000a2"
	if _, err := service.startWithAuthorization(ctx, plain, false, ""); err != nil {
		t.Fatalf("发起未授权批次失败：%v", err)
	}
	if _, err := service.startWithAuthorization(ctx, authorized, false, "actor-1"); err != nil {
		t.Fatalf("发起授权批次失败：%v", err)
	}
	plainClaim, err := service.claimFiling(ctx, plain)
	if err != nil {
		t.Fatalf("领取未授权批次失败：%v", err)
	}
	if plainClaim.run.authorized {
		t.Fatal("未传授权的批次不应带出授权标记")
	}
	authorizedClaim, err := service.claimFiling(ctx, authorized)
	if err != nil {
		t.Fatalf("领取授权批次失败：%v", err)
	}
	if !authorizedClaim.run.authorized {
		t.Fatal("已授权的批次应带出授权标记")
	}
}
